import json
from pathlib import Path
import subprocess
import tempfile
import unittest


SCRIPTS = Path(__file__).resolve().parent


class GitFixture(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory(prefix="fork git fixture ")
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.git("init", "-q")
        self.git("config", "user.name", "Fork Test")
        self.git("config", "user.email", "fork-test@example.invalid")
        self.git("config", "commit.gpgsign", "false")

    def git(self, *args):
        return subprocess.check_output(["git", *args], cwd=self.root, text=True).strip()

    def write(self, path, text):
        path = self.root / path
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text)

    def commit(self, message, *parents):
        self.git("add", "-A")
        parent_flags = [flag for parent in parents for flag in ("-p", parent)]
        return self.git("commit-tree", self.git("write-tree"), *parent_flags, "-m", message)

    def run_script(self, name, *args):
        return subprocess.run(["python3", str(SCRIPTS / name), *args], cwd=self.root, text=True, capture_output=True)


class MergeConflictKPI(GitFixture):
    def test_history_and_drift_in_space_path(self):
        path = "backend/internal/service/openai_gateway.go"
        self.write(path, "base\n")
        base = self.commit("base")
        self.write(path, "fork\n")
        self.write("frontend/src/i18n/locales/en/a b.ts", "new\n")
        fork = self.commit("fork", base)
        self.git("checkout", "-q", "--force", "--detach", base)
        self.write(path, "upstream\n")
        upstream = self.commit("upstream", base)
        self.git("update-ref", "refs/remotes/custom/main", upstream)
        self.git("checkout", "-q", "--force", "--detach", fork)
        merged = self.commit("merge", fork, upstream)
        self.git("checkout", "-q", "--detach", merged)
        report = self.run_script("merge_conflict_kpi.py", "--format", "json")
        self.assertEqual(report.returncode, 0, report.stderr)
        entry, = json.loads(report.stdout)["merges"]
        self.assertEqual(entry["merge_bases"], [base])
        self.assertEqual(entry["collisions"], [path])
        self.assertEqual(entry["buckets"]["gateway_hotpath"]["files"], 1)
        report = self.run_script("merge_conflict_kpi.py", "drift", "--upstream-ref", "custom/main", "--format", "json")
        self.assertEqual(report.returncode, 0, report.stderr)
        drift = json.loads(report.stdout)
        self.assertEqual((drift["added_files"], drift["modified_upstream_files"], drift["added_lines"], drift["deleted_lines"]), (1, 1, 2, 1))
        self.assertEqual(drift["buckets"]["frontend_i18n"]["percent"], 50)
        report = self.run_script("merge_conflict_kpi.py", "history")
        self.assertIn("| Bucket | Files | Share |", report.stdout)
        self.assertIn("requires --upstream-ref", self.run_script("merge_conflict_kpi.py", "drift").stderr)

    def test_criss_cross_reports_all_best_bases(self):
        base = self.commit("base")
        self.write("item", "left\n")
        left = self.commit("left", base)
        self.write("item", "right\n")
        right = self.commit("right", base)
        m1 = self.commit("merge right into left", left, right)
        m2 = self.commit("merge left into right", right, left)
        self.write("item", "final\n")
        head = self.commit("final merge", m1, m2)
        report = self.run_script("merge_conflict_kpi.py", "history", "--head", head, "--format", "json", "-n", "1")
        self.assertEqual(report.returncode, 0, report.stderr)
        entry, = json.loads(report.stdout)["merges"]
        self.assertCountEqual(entry["merge_bases"], [left, right])
        self.assertEqual(entry["collisions"], ["item"])
