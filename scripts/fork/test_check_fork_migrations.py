from hashlib import sha256
from pathlib import Path
from subprocess import check_output

from scripts.fork.check_fork_migrations import MAX_HISTORICAL_FORK_MIGRATIONS, validate_ci
from scripts.fork.test_merge_conflict_kpi import GitFixture, SCRIPTS

FROZEN_HISTORICAL_SHA256 = "8e35d056447f0af7707f19cb88d84ad119b1fc38693681c4beb7c20333bdeadd"


class CheckForkMigrations(GitFixture):
    def setUp(self):
        super().setUp()
        self.path = "backend/migrations/"
        self.write(self.path + "001_init.sql", "SELECT 1;\n")
        self.write(self.path + "235_group_model_allowlist.sql", "SELECT 2;\n")
        self.upstream = self.commit("upstream")
        self.git("checkout", "-q", "--detach", self.upstream)

    def check(self):
        head = self.commit("fork", self.upstream)
        self.git("checkout", "-q", "--detach", head)
        return self.run_script("check_fork_migrations.py", "--upstream-ref", self.upstream)

    def test_historical_manifest_is_frozen_and_bounded(self):
        raw = (SCRIPTS / "historical_fork_migrations.txt").read_bytes()
        lines = [line.strip() for line in raw.decode().splitlines() if line.strip()]
        self.assertLessEqual(len(lines), MAX_HISTORICAL_FORK_MIGRATIONS)
        self.assertEqual(len(lines), len(set(lines)))
        self.assertEqual(sha256(raw).hexdigest(), FROZEN_HISTORICAL_SHA256)

    def test_historical_and_valid_fork_names(self):
        historical = (SCRIPTS / "historical_fork_migrations.txt").read_text().splitlines()[0]
        self.write(self.path + historical, "SELECT 3;\n")
        self.write(self.path + "fork_202802291459_index_notx.sql", "SELECT 4;\n")
        # The actual frozen file is optional in a fixture upstream, but when present its fork bytes must match.
        data = check_output(["git", "show", "HEAD:" + self.path + "235_group_model_allowlist.sql"], cwd=SCRIPTS)
        (self.root / self.path / "235_group_model_allowlist.sql").write_bytes(data)
        result = self.check()
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_rejects_new_numeric_bad_dates_duplicates_and_changed_upstream(self):
        for name in ("308_new.sql", "260b_bypass.sql", "fork_202602291200_bad.sql", "fork_202612041500_one.sql",
                     "fork_202612041500_two.sql", "001_init.sql", "235_group_model_allowlist.sql"):
            self.write(self.path + name, "SELECT 3;\n")
        result = self.check()
        self.assertEqual(result.returncode, 1)
        for message in ("308_new.sql", "260b_bypass.sql", "invalid fork migration timestamp", "duplicate fork migration timestamp",
                        "unapproved upstream migration difference: 001_init.sql", "frozen SHA256 changed: 235_group_model_allowlist.sql"):
            self.assertIn(message, result.stderr)

    def test_ci_offline_check_blocks_numeric_and_diverged_tampering(self):
        mig_dir = Path(self.root) / self.path
        upstream_manifest = {"001_init.sql", "235_group_model_allowlist.sql"}
        historical = {"180_legacy_fork.sql"}
        diverged = {"235_group_model_allowlist.sql": sha256((mig_dir / "235_group_model_allowlist.sql").read_bytes()).hexdigest()}

        self.write(self.path + "180_legacy_fork.sql", "SELECT 1;\n")
        self.write(self.path + "fork_202612041800_ok.sql", "SELECT 1;\n")
        files = {p.name: p for p in mig_dir.glob("*.sql")}
        self.assertEqual(validate_ci(files, upstream_manifest, historical, diverged), [])

        self.write(self.path + "308_new.sql", "SELECT 1;\n")
        self.write(self.path + "260b_bypass.sql", "SELECT 1;\n")
        self.write(self.path + "235_group_model_allowlist.sql", "SELECT 999;\n")
        files = {p.name: p for p in mig_dir.glob("*.sql")}
        errors = "\n".join(validate_ci(files, upstream_manifest, historical, diverged))
        for expected in ("308_new.sql", "260b_bypass.sql", "frozen SHA256 changed: 235_group_model_allowlist.sql"):
            self.assertIn(expected, errors)
