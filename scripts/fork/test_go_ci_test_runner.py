#!/usr/bin/env python3
"""Unit and real-Go-compiler regression tests for scripts/fork/go_ci_test_runner.py."""

from __future__ import annotations

import importlib.util
import re
import tempfile
import unittest
from pathlib import Path

MODULE_PATH = Path(__file__).resolve().parent / "go_ci_test_runner.py"
SPEC = importlib.util.spec_from_file_location("go_ci_test_runner", MODULE_PATH)
assert SPEC and SPEC.loader
runner = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(runner)


def _write_temp_go_module(root: Path, files: dict[str, str]) -> Path:
    (root / "go.mod").write_text("module example.com/testmod\n\ngo 1.21\n", encoding="utf-8")
    for rel, content in files.items():
        path = root / rel
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(content, encoding="utf-8")
    return root


class GoCITestRunnerUnitTest(unittest.TestCase):
    def test_parse_go_list_stream_handles_multiple_objects(self) -> None:
        raw = '{"ImportPath":"a"}\n{"ImportPath":"b","TestGoFiles":["b_test.go"]}\n'
        pkgs = runner.parse_go_list_stream(raw)
        self.assertEqual([p["ImportPath"] for p in pkgs], ["a", "b"])

    def test_shard_patterns_are_disjoint_and_exhaustive_for_edge_names(self) -> None:
        sample = {
            "TestAlpha",
            "TestBilling",
            "TestCatalog",
            "TestDelta",
            "TestLimits",
            "TestModel",
            "TestOpenAI",
            "TestPricing",
            "TestQuota",
            "TestRouter",
            "TestZebra",
            "Test_underscore",
            "Test0Digit",
            "Test中文",
            "Test",
            "FuzzParseGatewayRequest",
            "ExampleNewService",
        }
        shard_sets = [
            {n for n in sample if re.search(pat, n)}
            for pat in runner.SERVICE_SHARD_PATTERNS
        ]
        runner.verify_shard_sets(sample, shard_sets)

    def test_verify_shard_sets_rejects_empty_overlap_and_missing(self) -> None:
        all_names = {"TestA", "TestD", "TestO", "FuzzX"}
        with self.assertRaises(runner.RunnerError):
            runner.verify_shard_sets(set(), [{"TestA"}])
        with self.assertRaises(runner.RunnerError):
            runner.verify_shard_sets(all_names, [{"TestA"}, set(), {"TestD"}, {"TestO", "FuzzX"}])
        with self.assertRaises(runner.RunnerError):
            runner.verify_shard_sets(all_names, [{"TestA", "TestD"}, {"TestD"}, {"TestO"}, {"FuzzX"}])
        with self.assertRaises(runner.RunnerError):
            runner.verify_shard_sets(all_names, [{"TestA"}, {"TestD"}, {"TestO"}])

    def test_real_go_compiler_catches_indented_testmain_xtest_and_transitive_not_unit_stubs(self) -> None:
        """End-to-end regression for Codex P1-1 and P1-2 using real `go list`, `go test -c`, and Go AST."""
        with tempfile.TemporaryDirectory() as tmp:
            mod_dir = _write_temp_go_module(
                Path(tmp),
                {
                    "internal/service/svc.go": "package service\nfunc Add(a, b int) int { return a + b }\n",
                    "internal/service/plain_test.go": (
                        "package service\n"
                        'import "testing"\n'
                        "func TestPlain(t *testing.T) {}\n"
                    ),
                    # Approved !unit stub defines stubRepo; unit stub defines same symbol under unit tag.
                    "internal/service/antigravity_default_test_stubs_test.go": (
                        "//go:build !unit\n"
                        "package service\n"
                        "type stubRepo struct{}\n"
                    ),
                    "internal/service/unit_stub_test.go": (
                        "//go:build unit\n"
                        "package service\n"
                        "type stubRepo struct{}\n"
                    ),
                    # Multi-hop helper_test.go -> consumer_test.go using aliased testing import (Codex P1-2A reproducer!)
                    "internal/service/helper_test.go": (
                        "package service\n"
                        "func newRepo() *stubRepo { return &stubRepo{} }\n"
                    ),
                    "internal/service/consumer_test.go": (
                        "package service\n"
                        'import tt "testing"\n'
                        "func TestConsumerViaHelper(t *tt.T) { _ = newRepo() }\n"
                    ),
                    # Same-name different-implementation test across unit and integration tags (Codex P1-1 reproducer!)
                    "internal/service/mode_unit_test.go": (
                        "//go:build unit\n"
                        "package service\n"
                        'import "testing"\n'
                        "func TestMode(t *testing.T) {}\n"
                    ),
                    "internal/service/mode_integration_test.go": (
                        "//go:build integration\n"
                        "package service\n"
                        'import "testing"\n'
                        "func TestMode(t *testing.T) {}\n"
                    ),
                    # Indented func, ordinary TestMain(t *testing.T), comment fake func (Codex P1-1 reproducer!)
                    "internal/service/delta_integration_test.go": (
                        "//go:build integration\n"
                        "package service\n"
                        'import "testing"\n'
                        "/* func TestFakeInComment(t *testing.T) {} */\n"
                        "func TestKnown(t *testing.T) {}\n"
                        "  func TestIndented(t *testing.T) {}\n"
                        "func TestMain(t *testing.T) {}\n"
                        "func FuzzInteg(f *testing.F) { f.Fuzz(func(t *testing.T, s string) {}) }\n"
                    ),
                    # External test package (_test) integration test.
                    "internal/service/ext_integration_test.go": (
                        "//go:build integration\n"
                        "package service_test\n"
                        'import "testing"\n'
                        "func TestExternalPkgInteg(t *testing.T) {}\n"
                    ),
                    # Pure unit package should be excluded.
                    "internal/handler/h.go": "package handler\n",
                    "internal/handler/h_test.go": 'package handler\nimport "testing"\nfunc TestH(t *testing.T) {}\n',
                    # Newly added package with XTestGoFiles integration test should run whole.
                    "internal/newpkg/n.go": "package newpkg\n",
                    "internal/newpkg/n_integration_test.go": (
                        "//go:build integration\n"
                        "package newpkg_test\n"
                        'import "testing"\n'
                        "func TestNewPkgXTest(t *testing.T) {}\n"
                    ),
                },
            )

            unit_pkgs = runner._go_list_packages(mod_dir, "unit")
            integ_pkgs = runner._go_list_packages(mod_dir, "integration")
            plan = runner.plan_integration_targets(
                unit_pkgs,
                integ_pkgs,
                backend_dir=mod_dir,
                service_pkg="example.com/testmod/internal/service",
                cmd_server_pkg="example.com/testmod/cmd/server",
                include_cmd_server=False,
            )
            by_pkg = {e["pkg"]: e for e in plan}

            self.assertNotIn("example.com/testmod/internal/handler", by_pkg)
            self.assertEqual(by_pkg["example.com/testmod/internal/newpkg"]["mode"], "whole")

            svc = by_pkg["example.com/testmod/internal/service"]
            self.assertEqual(svc["mode"], "filtered")
            for expected in (
                "TestKnown",
                "TestIndented",
                "TestMain",
                "FuzzInteg",
                "TestExternalPkgInteg",
                "TestConsumerViaHelper",
                "TestMode",
            ):
                self.assertRegex(expected, svc["regex"], f"missing {expected}")
            self.assertNotRegex("TestPlain", svc["regex"])
            self.assertNotRegex("TestFakeInComment", svc["regex"])

    def test_method_only_stub_and_var_init_and_unit_only_test_init_and_nongo_diff_fallback_whole(self) -> None:
        """Regression for Codex P1-2B, P1-2C, and non-Go build file diffs."""
        with tempfile.TemporaryDirectory() as tmp:
            mod_dir = _write_temp_go_module(
                Path(tmp),
                {
                    # Method-only unapproved delta stub in internal/service -> fallback whole.
                    "internal/service/svc.go": "package service\ntype sharedStub struct{}\n",
                    "internal/service/method_unit_test.go": "//go:build unit\npackage service\nfunc (s *sharedStub) Save() error { return nil }\n",
                    "internal/service/method_integ_test.go": "//go:build integration\npackage service\nfunc (s *sharedStub) Save() error { return nil }\n",
                    "internal/service/method_consumer_test.go": 'package service\nimport "testing"\nfunc TestSave(t *testing.T) { _ = (&sharedStub{}).Save() }\n',
                    # Package-level var _ = register() in unit-only non-test file -> must run whole.
                    "internal/varinit/base.go": "package varinit\nvar registered bool\nfunc register() int { registered = true; return 1 }\n",
                    "internal/varinit/reg_unit.go": "//go:build unit\npackage varinit\nvar _ = register()\n",
                    "internal/varinit/base_test.go": 'package varinit\nimport "testing"\nfunc TestReg(t *testing.T) {}\n',
                    # Unit-only test file with init() side effect -> must run whole in integration.
                    "internal/unittestinit/base.go": "package unittestinit\nvar flag bool\n",
                    "internal/unittestinit/side_unit_test.go": "//go:build unit\npackage unittestinit\nfunc init() { flag = true }\n",
                    "internal/unittestinit/base_test.go": 'package unittestinit\nimport "testing"\nfunc TestUnitTestInit(t *testing.T) {}\n',
                },
            )
            unit_pkgs = runner._go_list_packages(mod_dir, "unit")
            integ_pkgs = runner._go_list_packages(mod_dir, "integration")
            plan = runner.plan_integration_targets(
                unit_pkgs,
                integ_pkgs,
                backend_dir=mod_dir,
                service_pkg="example.com/testmod/internal/service",
                cmd_server_pkg="example.com/testmod/cmd/server",
                include_cmd_server=False,
            )
            by_pkg = {e["pkg"]: e for e in plan}
            self.assertEqual(by_pkg["example.com/testmod/internal/service"]["mode"], "whole")
            self.assertIn("unapproved shared stub/method", by_pkg["example.com/testmod/internal/service"]["reason"])
            self.assertEqual(by_pkg["example.com/testmod/internal/varinit"]["mode"], "whole")
            self.assertIn("init/var side effect", by_pkg["example.com/testmod/internal/varinit"]["reason"])
            self.assertEqual(by_pkg["example.com/testmod/internal/unittestinit"]["mode"], "whole")
            self.assertIn("init/var side effect", by_pkg["example.com/testmod/internal/unittestinit"]["reason"])

        # Non-Go EmbedFiles difference must force whole without invoking Go AST parser.
        nongo_plan = runner.plan_integration_targets(
            [{"ImportPath": "example.com/emb", "Dir": "/nonexistent", "EmbedFiles": ["a.txt"]}],
            [{"ImportPath": "example.com/emb", "Dir": "/nonexistent", "EmbedFiles": ["b.txt"]}],
            include_cmd_server=False,
        )
        self.assertEqual(nongo_plan[0]["mode"], "whole")
        self.assertIn("non-Go build files", nongo_plan[0]["reason"])

    def test_unapproved_stub_delta_or_init_or_non_test_diff_falls_back_whole(self) -> None:
        """Fail-safe guarantee: any unapproved shared stub, init(), or GoFiles diff forces whole package."""
        with tempfile.TemporaryDirectory() as tmp:
            mod_dir = _write_temp_go_module(
                Path(tmp),
                {
                    # Case 1: unapproved !unit stub file referenced by shared test in service -> fallback whole.
                    "internal/service/svc.go": "package service\n",
                    "internal/service/unapproved_stub_test.go": (
                        "//go:build !unit\npackage service\ntype customStub struct{}\n"
                    ),
                    "internal/service/unit_custom_stub_test.go": (
                        "//go:build unit\npackage service\ntype customStub struct{}\n"
                    ),
                    "internal/service/shared_test.go": (
                        'package service\nimport "testing"\nfunc TestShared(t *testing.T) { _ = customStub{} }\n'
                    ),
                    # Case 2: non-test GoFiles differ between unit and integration (identical test files) -> must run whole.
                    "internal/nontestdiff/prod_unit.go": "//go:build unit\npackage nontestdiff\nfunc Mode() string { return \"unit\" }\n",
                    "internal/nontestdiff/prod_other.go": "//go:build !unit\npackage nontestdiff\nfunc Mode() string { return \"other\" }\n",
                    "internal/nontestdiff/common_test.go": 'package nontestdiff\nimport "testing"\nfunc TestMode(t *testing.T) { _ = Mode() }\n',
                    # Case 3: unit-only non-test file with init() side effect -> must run whole in integration.
                    "internal/unitinit/base.go": "package unitinit\nvar Flag bool\n",
                    "internal/unitinit/init_unit.go": "//go:build unit\npackage unitinit\nfunc init() { Flag = true }\n",
                    "internal/unitinit/base_test.go": 'package unitinit\nimport "testing"\nfunc TestFlag(t *testing.T) {}\n',
                    # Case 4: pure unit-only helper file without init() -> does NOT force integration rerun.
                    "internal/unithelper/base.go": "package unithelper\n",
                    "internal/unithelper/helper_unit.go": "//go:build unit\npackage unithelper\nfunc HelperForUnitOnly() int { return 1 }\n",
                    "internal/unithelper/base_test.go": 'package unithelper\nimport "testing"\nfunc TestBase(t *testing.T) {}\n',
                },
            )
            unit_pkgs = runner._go_list_packages(mod_dir, "unit")
            integ_pkgs = runner._go_list_packages(mod_dir, "integration")
            plan = runner.plan_integration_targets(
                unit_pkgs,
                integ_pkgs,
                backend_dir=mod_dir,
                service_pkg="example.com/testmod/internal/service",
                cmd_server_pkg="example.com/testmod/cmd/server",
                include_cmd_server=False,
            )
            by_pkg = {e["pkg"]: e for e in plan}
            self.assertEqual(by_pkg["example.com/testmod/internal/service"]["mode"], "whole")
            self.assertIn("unapproved shared stub", by_pkg["example.com/testmod/internal/service"]["reason"])
            self.assertEqual(by_pkg["example.com/testmod/internal/nontestdiff"]["mode"], "whole")
            self.assertIn("non-test", by_pkg["example.com/testmod/internal/nontestdiff"]["reason"])
            self.assertEqual(by_pkg["example.com/testmod/internal/unitinit"]["mode"], "whole")
            self.assertIn("init/var side effect", by_pkg["example.com/testmod/internal/unitinit"]["reason"])
            self.assertNotIn("example.com/testmod/internal/unithelper", by_pkg)

    def test_delta_file_with_init_falls_back_whole(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            mod_dir = _write_temp_go_module(
                Path(tmp),
                {
                    "internal/service/svc.go": "package service\n",
                    "internal/service/init_integ_test.go": (
                        '//go:build integration\npackage service\nimport "testing"\n'
                        "func init() {}\n"
                        "func TestInitDelta(t *testing.T) {}\n"
                    ),
                },
            )
            unit_pkgs = runner._go_list_packages(mod_dir, "unit")
            integ_pkgs = runner._go_list_packages(mod_dir, "integration")
            plan = runner.plan_integration_targets(
                unit_pkgs,
                integ_pkgs,
                backend_dir=mod_dir,
                service_pkg="example.com/testmod/internal/service",
                cmd_server_pkg="example.com/testmod/cmd/server",
                include_cmd_server=False,
            )
            self.assertEqual(plan[0]["mode"], "whole")
            self.assertIn("init/var side effect", plan[0]["reason"])

    def test_plan_integration_targets_can_exclude_cmd_server(self) -> None:
        unit_pkgs = [
            {"ImportPath": runner.CMD_SERVER_PKG, "Dir": "/tmp", "TestGoFiles": ["a_test.go"]},
            {"ImportPath": "github.com/Wei-Shaw/sub2api/internal/middleware", "Dir": "/tmp", "TestGoFiles": []},
        ]
        integ_pkgs = [
            {"ImportPath": runner.CMD_SERVER_PKG, "Dir": "/tmp", "TestGoFiles": ["a_test.go", "b_integration_test.go"]},
            {"ImportPath": "github.com/Wei-Shaw/sub2api/internal/middleware", "Dir": "/tmp", "TestGoFiles": ["m_integration_test.go"]},
        ]
        plan = runner.plan_integration_targets(unit_pkgs, integ_pkgs, include_cmd_server=False)
        self.assertEqual([e["pkg"] for e in plan], ["github.com/Wei-Shaw/sub2api/internal/middleware"])

    def test_parse_args_accepts_all_subcommands(self) -> None:
        self.assertEqual(runner.parse_args(["unit-other"]).command, "unit-other")
        self.assertEqual(runner.parse_args(["verify-shards"]).command, "verify-shards")
        shard_args = runner.parse_args(["service-shard", "--shard", "0", "--total", "4", "--verify-shards"])
        self.assertEqual(shard_args.shard, 0)
        self.assertTrue(shard_args.verify_shards)
        integ_args = runner.parse_args(["integration", "--exclude-cmd-server", "--scope", "service-only"])
        self.assertTrue(integ_args.exclude_cmd_server)
        self.assertEqual(integ_args.scope, "service-only")

    def test_ast_discovery_skips_go_test_compile_and_falls_back_on_dot_import_or_alias(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            mod_dir = _write_temp_go_module(
                Path(tmp),
                {
                    "internal/service/svc.go": "package service\n",
                    "internal/service/shared_test.go": (
                        'package service\nimport (\n\t"fmt"\n\ttt "testing"\n)\n'
                        "func TestSharedUnit(t *tt.T) {}\n"
                        "func FuzzSeed(f *tt.F) {}\n"
                        'func Example_shared() {\n\tfmt.Println("ok")\n\t// Output: ok\n}\n'
                        'func Example_noOutput() {\n\tfmt.Println("skip")\n}\n'
                    ),
                    "internal/service/extra_integration_test.go": (
                        '//go:build integration\npackage service\nimport (\n\t"fmt"\n\ttt "testing"\n)\n'
                        "func TestMain(t *tt.T) {}\n"
                        "func TestDeltaOnly(t *tt.T) {}\n"
                        'func Example_deltaEmpty() {\n\t// Output:\n}\n'
                        'func Example_deltaIgnored() {\n\tfmt.Println("skip")\n}\n'
                    ),
                },
            )
            unit_pkgs = runner._go_list_packages(mod_dir, "unit")
            integ_pkgs = runner._go_list_packages(mod_dir, "integration")
            svc_pkg = "example.com/testmod/internal/service"

            # Verify AST discovery matches real Go compiler -test.list . exactly,
            # and plan_integration_targets does not need to invoke list_runnable_fn.
            compile_calls: list[str] = []

            def fail_if_compiled(backend_dir: Path, tag: str, pkg: str) -> set[str]:
                compile_calls.append(f"{tag}:{pkg}")
                return runner.list_runnable_tests_via_go(backend_dir, tag, pkg)

            plan = runner.plan_integration_targets(
                unit_pkgs,
                integ_pkgs,
                backend_dir=mod_dir,
                service_pkg=svc_pkg,
                cmd_server_pkg="example.com/testmod/cmd/server",
                include_cmd_server=False,
                list_runnable_fn=fail_if_compiled,
            )
            self.assertEqual(compile_calls, [])
            self.assertEqual(len(plan), 1)
            self.assertEqual(plan[0]["mode"], "filtered")
            self.assertIn("Go-AST-verified", plan[0]["reason"])
            selected = set(plan[0]["regex"].removeprefix("^(").removesuffix(")$").split("|"))
            go_unit = runner.list_runnable_tests_via_go(mod_dir, "unit", svc_pkg)
            go_integ = runner.list_runnable_tests_via_go(mod_dir, "integration", svc_pkg)
            self.assertEqual(selected, go_integ - go_unit)
            self.assertEqual(selected, {"TestMain", "TestDeltaOnly", "Example_deltaEmpty"})

            # Unrecognized parameter type (e.g., type alias) must mark ast_discovery_exact=False fail-closed.
            (mod_dir / "internal/service/alias_integration_test.go").write_text(
                '//go:build integration\npackage service\nimport "testing"\n'
                "type AliasT = testing.T\n"
                "func TestViaTypeAlias(t *AliasT) {}\n",
                encoding="utf-8",
            )
            ast_alias = runner.inspect_package_ast(
                mod_dir / "internal/service",
                ["shared_test.go", "extra_integration_test.go", "alias_integration_test.go"],
                ["extra_integration_test.go", "alias_integration_test.go"],
                runner.APPROVED_SERVICE_STUB_FILES,
                [],
                [],
                ["shared_test.go"],
            )
            self.assertFalse(ast_alias["ast_discovery_exact"])
            self.assertIn("TestViaTypeAlias", ast_alias["ast_discovery_fallback_reason"])

            # Valid Go dot-import of testing must mark ast_discovery_exact=False and fall back
            # cleanly to real Go compiler -test.list . without missing the test.
            (mod_dir / "internal/service/alias_integration_test.go").unlink()
            (mod_dir / "internal/service/dot_integration_test.go").write_text(
                '//go:build integration\npackage service\nimport . "testing"\n'
                "func TestViaDotImport(t *T) {}\n",
                encoding="utf-8",
            )
            compile_calls.clear()
            integ_pkgs_dot = runner._go_list_packages(mod_dir, "integration")
            plan_dot = runner.plan_integration_targets(
                unit_pkgs,
                integ_pkgs_dot,
                backend_dir=mod_dir,
                service_pkg=svc_pkg,
                cmd_server_pkg="example.com/testmod/cmd/server",
                include_cmd_server=False,
                list_runnable_fn=fail_if_compiled,
            )
            self.assertEqual(len(compile_calls), 2)
            selected_dot = set(plan_dot[0]["regex"].removeprefix("^(").removesuffix(")$").split("|"))
            self.assertIn("TestViaDotImport", selected_dot)

    def test_plan_integration_targets_scopes_partition_non_cmd_server_targets(self) -> None:
        unit_pkgs = [
            {"ImportPath": runner.CMD_SERVER_PKG, "Dir": "/tmp", "TestGoFiles": ["a_test.go"]},
            {"ImportPath": runner.SERVICE_PKG, "Dir": "/tmp", "TestGoFiles": ["s_test.go"]},
            {"ImportPath": "github.com/Wei-Shaw/sub2api/internal/middleware", "Dir": "/tmp", "TestGoFiles": []},
        ]
        integ_pkgs = [
            {"ImportPath": runner.CMD_SERVER_PKG, "Dir": "/tmp", "TestGoFiles": ["a_test.go", "b_integration_test.go"]},
            {"ImportPath": runner.SERVICE_PKG, "Dir": "/tmp", "TestGoFiles": ["s_test.go", "s_integ_test.go"]},
            {"ImportPath": "github.com/Wei-Shaw/sub2api/internal/middleware", "Dir": "/tmp", "TestGoFiles": ["m_integration_test.go"]},
        ]

        def fake_ast(*_args: object, **_kwargs: object) -> dict[str, object]:
            return {
                "safe_to_filter": True,
                "ast_discovery_exact": True,
                "unit_runnable_tests": ["TestUnit"],
                "integ_runnable_tests": ["TestUnit", "TestServiceInteg"],
                "delta_declared_tests": ["TestServiceInteg"],
                "consumer_tests": [],
                "consumer_files": [],
            }

        all_plan = runner.plan_integration_targets(
            unit_pkgs, integ_pkgs, backend_dir=Path("/tmp"), include_cmd_server=False, scope="all", ast_inspect_fn=fake_ast
        )
        non_svc = runner.plan_integration_targets(
            unit_pkgs, integ_pkgs, backend_dir=Path("/tmp"), include_cmd_server=False, scope="non-service", ast_inspect_fn=fake_ast
        )
        svc_only = runner.plan_integration_targets(
            unit_pkgs, integ_pkgs, backend_dir=Path("/tmp"), include_cmd_server=False, scope="service-only", ast_inspect_fn=fake_ast
        )
        non_svc_pkgs = {e["pkg"] for e in non_svc}
        svc_only_pkgs = {e["pkg"] for e in svc_only}
        self.assertEqual(non_svc_pkgs & svc_only_pkgs, set())
        self.assertEqual(non_svc_pkgs | svc_only_pkgs, {e["pkg"] for e in all_plan})
        self.assertEqual(svc_only_pkgs, {runner.SERVICE_PKG})
        self.assertEqual(non_svc_pkgs, {"github.com/Wei-Shaw/sub2api/internal/middleware"})

    def test_testmain_m_harness_in_delta_or_unit_only_falls_back_whole(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            mod_dir = _write_temp_go_module(
                Path(tmp),
                {
                    "internal/service/svc.go": "package service\n",
                    "internal/service/shared_test.go": (
                        'package service\nimport "testing"\nfunc TestShared(t *testing.T) {}\n'
                    ),
                    "internal/service/harness_integration_test.go": (
                        '//go:build integration\npackage service\nimport "testing"\n'
                        "func TestMain(m *testing.M) { m.Run() }\n"
                        "func TestFresh(t *testing.T) {}\n"
                    ),
                },
            )
            unit_pkgs = runner._go_list_packages(mod_dir, "unit")
            integ_pkgs = runner._go_list_packages(mod_dir, "integration")
            svc_pkg = "example.com/testmod/internal/service"
            plan = runner.plan_integration_targets(
                unit_pkgs,
                integ_pkgs,
                backend_dir=mod_dir,
                service_pkg=svc_pkg,
                cmd_server_pkg="example.com/testmod/cmd/server",
                include_cmd_server=False,
            )
            self.assertEqual(plan[0]["mode"], "whole")
            self.assertIn("TestMain(*testing.M)", plan[0]["reason"])

            # Reverse direction: unit-only TestMain(m *testing.M) disappearing in integration must also run whole.
            (mod_dir / "internal/service/harness_integration_test.go").unlink()
            (mod_dir / "internal/service/harness_unit_test.go").write_text(
                '//go:build unit\npackage service\nimport "testing"\n'
                "func TestMain(m *testing.M) { m.Run() }\n",
                encoding="utf-8",
            )
            unit_pkgs2 = runner._go_list_packages(mod_dir, "unit")
            integ_pkgs2 = runner._go_list_packages(mod_dir, "integration")
            plan2 = runner.plan_integration_targets(
                unit_pkgs2,
                integ_pkgs2,
                backend_dir=mod_dir,
                service_pkg=svc_pkg,
                cmd_server_pkg="example.com/testmod/cmd/server",
                include_cmd_server=False,
            )
            self.assertEqual(plan2[0]["mode"], "whole")
            self.assertIn("TestMain(*testing.M)", plan2[0]["reason"])

    def test_split_scopes_allow_legitimate_empty_delta_and_fail_on_missing_pkg(self) -> None:
        unit_pkgs = [
            {"ImportPath": runner.SERVICE_PKG, "Dir": "/tmp", "TestGoFiles": ["s_test.go"]},
            {"ImportPath": "github.com/Wei-Shaw/sub2api/internal/other", "Dir": "/tmp", "TestGoFiles": []},
        ]
        integ_pkgs_only_other = [
            {"ImportPath": runner.SERVICE_PKG, "Dir": "/tmp", "TestGoFiles": ["s_test.go"]},
            {"ImportPath": "github.com/Wei-Shaw/sub2api/internal/other", "Dir": "/tmp", "TestGoFiles": ["o_integ_test.go"]},
        ]
        # service-only has valid service package with zero delta -> returns [] instead of raising.
        self.assertEqual(
            runner.plan_integration_targets(
                unit_pkgs, integ_pkgs_only_other, backend_dir=Path("/tmp"), include_cmd_server=False, scope="service-only"
            ),
            [],
        )
        # Missing service package in service-only scope still fails closed.
        with self.assertRaises(runner.RunnerError):
            runner.plan_integration_targets(
                unit_pkgs,
                [{"ImportPath": "github.com/Wei-Shaw/sub2api/internal/other", "Dir": "/tmp", "TestGoFiles": ["o_integ_test.go"]}],
                backend_dir=Path("/tmp"),
                include_cmd_server=False,
                scope="service-only",
            )
        # non-service has valid non-service packages with zero delta -> returns [] instead of raising.
        integ_pkgs_no_other_delta = [
            {"ImportPath": runner.SERVICE_PKG, "Dir": "/tmp", "TestGoFiles": ["s_test.go", "s_integ_test.go"]},
            {"ImportPath": "github.com/Wei-Shaw/sub2api/internal/other", "Dir": "/tmp", "TestGoFiles": []},
        ]
        self.assertEqual(
            runner.plan_integration_targets(
                unit_pkgs, integ_pkgs_no_other_delta, backend_dir=Path("/tmp"), include_cmd_server=False, scope="non-service"
            ),
            [],
        )
        # non-service + exclude cmd/server when only service and cmd/server exist must fail closed.
        with self.assertRaises(runner.RunnerError):
            runner.plan_integration_targets(
                unit_pkgs,
                [
                    {"ImportPath": runner.SERVICE_PKG, "Dir": "/tmp", "TestGoFiles": ["s_test.go"]},
                    {"ImportPath": runner.CMD_SERVER_PKG, "Dir": "/tmp", "TestGoFiles": ["c_test.go"]},
                ],
                backend_dir=Path("/tmp"),
                include_cmd_server=False,
                scope="non-service",
            )

    def test_filter_runnable_list_lines_ignores_logs_and_benchmarks(self) -> None:
        stdout = (
            "2026/12/18 16:46:32 Timezone initialized: UTC\n"
            "TestAlpha\n"
            "FuzzBeta\n"
            "ExampleGamma\n"
            "BenchmarkDelta\n"
            "ok\tgithub.com/Wei-Shaw/sub2api/internal/service\t1.0s\n"
        )
        self.assertEqual(
            runner.filter_runnable_list_lines(stdout),
            {"TestAlpha", "FuzzBeta", "ExampleGamma"},
        )


if __name__ == "__main__":
    unittest.main()
