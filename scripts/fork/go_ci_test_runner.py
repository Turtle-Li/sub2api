#!/usr/bin/env python3
"""Deterministic Go CI test sharding and integration-delta runner for Sub2API.

Design invariants:
1. Never weakens coverage: unit-other + all service shards + integration cover
   100% of original unit and integration test suites (including Fuzz seeds,
   Example tests, indented declarations, non-M TestMain, and transitive !unit
   stub consumers).
2. Uses `go list -json` (Go's own build-tag evaluator) to compare BOTH non-test
   source files (GoFiles/CgoFiles/SFiles/EmbedFiles) and test files
   (TestGoFiles/XTestGoFiles). Any non-test build-context difference forces
   whole-package execution.
3. For large filtered packages (internal/service), uses Go's own compiled test
   binaries (`-test.list .`) for the exact integration-minus-unit test diff,
   paired with Go's standard `go/parser` + `go/ast` inspector
   (`go_test_ast_inspect.go`) for transitive stub dependency closure and
   fail-safe whole-package fallback on init() or unapproved stubs.
4. Keeps `cmd/server`'s `TestProcessModeSubprocessMatrix` paired with
   `worker_handoff_integration_test.go` in integration so the `-race` server
   binary is built once via `sync.Once` without losing race coverage.
"""

from __future__ import annotations

import argparse
import json
import re
import subprocess
import sys
import tempfile
from pathlib import Path
from typing import Any, Callable

SERVICE_PKG = "github.com/Wei-Shaw/sub2api/internal/service"
CMD_SERVER_PKG = "github.com/Wei-Shaw/sub2api/cmd/server"
SUBPROCESS_MATRIX_TEST = "TestProcessModeSubprocessMatrix"

# Audited !unit stub files in internal/service whose shared test consumers are
# automatically tracked via Go AST transitive dependency closure. Any other
# integration-delta file that defines symbols referenced by shared files causes
# an automatic fail-safe fallback to whole-package execution.
APPROVED_SERVICE_STUB_FILES: tuple[str, ...] = (
    "antigravity_default_test_stubs_test.go",
)

# Short, anchored, mutually exclusive and collectively exhaustive Go RE2 patterns
# covering Test*, Fuzz*, Example*, digits, underscores, and non-ASCII suffixes.
SERVICE_SHARD_PATTERNS: tuple[str, ...] = (
    r"^Test[A-C]",
    r"^Test[D-L]",
    r"^Test[M-P]",
    r"^(Test([^A-P]|$)|Fuzz|Example)",
)

# Max single -run argument length well below Linux MAX_ARG_STRLEN (131072 bytes).
MAX_RUN_REGEX_BYTES = 32_768

GO_LIST_NAME_RE = re.compile(r"^(?:Test|Fuzz|Example|Benchmark)[^\s]*$")
AST_INSPECTOR_GO = Path(__file__).resolve().parent / "go_test_ast_inspect.go"

GO_NON_TEST_FILE_FIELDS: tuple[str, ...] = (
    "GoFiles",
    "CgoFiles",
)
NON_GO_BUILD_FILE_FIELDS: tuple[str, ...] = (
    "SFiles",
    "EmbedFiles",
    "SysoFiles",
)
NON_TEST_FILE_FIELDS: tuple[str, ...] = GO_NON_TEST_FILE_FIELDS + NON_GO_BUILD_FILE_FIELDS
TEST_FILE_FIELDS: tuple[str, ...] = (
    "TestGoFiles",
    "XTestGoFiles",
)


class RunnerError(ValueError):
    """Fail-closed error for invalid test selection or coverage mismatch."""


def parse_go_list_stream(raw: str) -> list[dict[str, Any]]:
    """Parse concatenated JSON objects emitted by `go list -json ./...`."""
    decoder = json.JSONDecoder()
    idx = 0
    length = len(raw)
    packages: list[dict[str, Any]] = []
    while idx < length:
        while idx < length and raw[idx].isspace():
            idx += 1
        if idx >= length:
            break
        obj, end = decoder.raw_decode(raw, idx)
        if not isinstance(obj, dict):
            raise RunnerError("go list emitted non-object JSON entry")
        packages.append(obj)
        idx = end
    return packages


def _go_list_packages(backend_dir: Path, build_tag: str) -> list[dict[str, Any]]:
    proc = subprocess.run(
        ["go", "list", f"-tags={build_tag}", "-json", "./..."],
        cwd=backend_dir,
        text=True,
        capture_output=True,
        check=False,
    )
    if proc.returncode != 0:
        raise RunnerError(f"go list -tags={build_tag} failed:\n{proc.stderr.strip()}")
    pkgs = parse_go_list_stream(proc.stdout)
    if not pkgs:
        raise RunnerError(f"go list -tags={build_tag} returned zero packages")
    return pkgs


def _extract_file_set(pkg: dict[str, Any] | None, fields: tuple[str, ...]) -> set[str]:
    if not pkg:
        return set()
    files: set[str] = set()
    for field in fields:
        entries = pkg.get(field) or []
        if not isinstance(entries, list):
            raise RunnerError(f"invalid {field} in package {pkg.get('ImportPath')!r}")
        for name in entries:
            if isinstance(name, str) and name:
                files.add(name)
    return files


def package_test_files(pkg: dict[str, Any] | None) -> set[str]:
    return _extract_file_set(pkg, TEST_FILE_FIELDS)


def package_non_test_files(pkg: dict[str, Any] | None) -> set[str]:
    return _extract_file_set(pkg, NON_TEST_FILE_FIELDS)


def build_anchored_regex(names: set[str]) -> str:
    if not names:
        raise RunnerError("cannot build -run regex from empty test set")
    ordered = sorted(names)
    escaped = [re.escape(name) for name in ordered]
    return "^(" + "|".join(escaped) + ")$"


def filter_runnable_list_lines(stdout: str) -> set[str]:
    """Keep runnable Test*, Fuzz*, Example* names from `-test.list` stdout (excluding Benchmarks)."""
    names: set[str] = set()
    for raw_line in stdout.splitlines():
        line = raw_line.strip()
        if not line:
            continue
        if not GO_LIST_NAME_RE.fullmatch(line):
            continue
        if line.startswith("Benchmark"):
            continue
        names.add(line)
    return names


def list_runnable_tests_via_go(backend_dir: Path, build_tag: str, pkg_import_path: str) -> set[str]:
    """Compile the package test binary with Go and list every runnable test/fuzz/example."""
    with tempfile.TemporaryDirectory(prefix="sub2api-go-list-") as tmpdir:
        bin_path = Path(tmpdir) / "pkg.test"
        compile_proc = subprocess.run(
            ["go", "test", f"-tags={build_tag}", "-c", "-o", str(bin_path), pkg_import_path],
            cwd=backend_dir,
            text=True,
            capture_output=True,
            check=False,
        )
        if compile_proc.returncode != 0:
            raise RunnerError(
                f"failed to compile {pkg_import_path} (-tags={build_tag}) test binary:\n"
                f"{compile_proc.stdout}\n{compile_proc.stderr}"
            )
        list_proc = subprocess.run(
            [str(bin_path), "-test.list", "."],
            cwd=backend_dir,
            text=True,
            capture_output=True,
            check=False,
        )
        if list_proc.returncode != 0:
            raise RunnerError(
                f"failed to list tests for {pkg_import_path} (-tags={build_tag}):\n"
                f"{list_proc.stderr.strip()}"
            )
        return filter_runnable_list_lines(list_proc.stdout)


def inspect_package_ast(
    pkg_dir: Path,
    all_integ_test_files: list[str],
    extra_test_files: list[str],
    approved_stub_files: tuple[str, ...] = APPROVED_SERVICE_STUB_FILES,
    unit_only_non_test_files: list[str] | None = None,
    unit_only_test_files: list[str] | None = None,
    all_unit_test_files: list[str] | None = None,
) -> dict[str, Any]:
    """Run Go's stdlib AST inspector to trace transitive stub dependencies and detect unsafe deltas."""
    req = {
        "pkg_dir": str(pkg_dir),
        "all_unit_test_files": sorted(all_unit_test_files or []),
        "all_integ_test_files": sorted(all_integ_test_files),
        "extra_test_files": sorted(extra_test_files),
        "unit_only_non_test_files": sorted(unit_only_non_test_files or []),
        "unit_only_test_files": sorted(unit_only_test_files or []),
        "approved_stub_files": list(approved_stub_files),
    }
    with tempfile.TemporaryDirectory(prefix="sub2api-ast-req-") as tmpdir:
        req_file = Path(tmpdir) / "request.json"
        req_file.write_text(json.dumps(req), encoding="utf-8")
        proc = subprocess.run(
            ["go", "run", str(AST_INSPECTOR_GO), "-request", str(req_file)],
            cwd=AST_INSPECTOR_GO.parent,
            text=True,
            capture_output=True,
            check=False,
        )
    if proc.returncode != 0:
        raise RunnerError(f"go_test_ast_inspect failed:\n{proc.stderr.strip()}")
    try:
        res = json.loads(proc.stdout)
    except json.JSONDecodeError as exc:
        raise RunnerError(f"invalid JSON from go_test_ast_inspect: {exc}") from exc
    if not isinstance(res, dict):
        raise RunnerError("go_test_ast_inspect returned non-object JSON")
    return res


def plan_integration_targets(
    unit_pkgs: list[dict[str, Any]],
    integ_pkgs: list[dict[str, Any]],
    *,
    backend_dir: Path | None = None,
    service_pkg: str = SERVICE_PKG,
    cmd_server_pkg: str = CMD_SERVER_PKG,
    include_cmd_server: bool = True,
    scope: str = "all",
    approved_stub_files: tuple[str, ...] = APPROVED_SERVICE_STUB_FILES,
    list_runnable_fn: Callable[[Path, str, str], set[str]] = list_runnable_tests_via_go,
    ast_inspect_fn: Callable[..., dict[str, Any]] = inspect_package_ast,
) -> list[dict[str, Any]]:
    """Build deterministic, fail-safe integration test plan from `go list -json` outputs."""
    if scope not in ("all", "service-only", "non-service"):
        raise RunnerError(f"unsupported integration scope: {scope!r}")

    unit_by_path = {pkg["ImportPath"]: pkg for pkg in unit_pkgs if "ImportPath" in pkg}
    integ_by_path = {pkg["ImportPath"]: pkg for pkg in integ_pkgs if "ImportPath" in pkg}

    if not integ_by_path:
        raise RunnerError("no packages returned for integration tag")

    eligible_paths = [
        p
        for p in sorted(integ_by_path)
        if (include_cmd_server or p != cmd_server_pkg)
        and (scope != "service-only" or p == service_pkg)
        and (scope != "non-service" or p != service_pkg)
    ]
    if not eligible_paths:
        raise RunnerError(
            f"no eligible integration packages matched scope={scope!r} "
            f"(include_cmd_server={include_cmd_server})"
        )

    plan: list[dict[str, Any]] = []
    for import_path in eligible_paths:
        integ_pkg = integ_by_path[import_path]
        unit_pkg = unit_by_path.get(import_path)
        integ_test_files = package_test_files(integ_pkg)
        unit_test_files = package_test_files(unit_pkg)
        extra_test_files = sorted(integ_test_files - unit_test_files)
        unit_only_test_files = sorted(unit_test_files - integ_test_files)

        integ_non_go = _extract_file_set(integ_pkg, NON_GO_BUILD_FILE_FIELDS)
        unit_non_go = _extract_file_set(unit_pkg, NON_GO_BUILD_FILE_FIELDS)
        integ_go_non_test = _extract_file_set(integ_pkg, GO_NON_TEST_FILE_FIELDS)
        unit_go_non_test = _extract_file_set(unit_pkg, GO_NON_TEST_FILE_FIELDS)
        integ_extra_non_test = sorted(integ_go_non_test - unit_go_non_test)
        unit_only_non_test = sorted(unit_go_non_test - integ_go_non_test)

        if import_path == cmd_server_pkg:
            if not include_cmd_server:
                continue
            plan.append(
                {
                    "pkg": import_path,
                    "mode": "whole",
                    "reason": "shares single -race server binary across subprocess matrix and handoff integration",
                }
            )
            continue

        if integ_non_go != unit_non_go:
            plan.append(
                {
                    "pkg": import_path,
                    "mode": "whole",
                    "reason": "non-Go build files (SFiles/EmbedFiles/SysoFiles) differ between unit and integration tags",
                }
            )
            continue

        if integ_extra_non_test:
            # Integration/!unit introduces non-test source files not present in unit:
            # run the entire package to protect against any runtime behavior shift.
            plan.append(
                {
                    "pkg": import_path,
                    "mode": "whole",
                    "reason": (
                        "integration-only non-test Go/Cgo build file(s) present: "
                        f"{integ_extra_non_test}"
                    ),
                }
            )
            continue

        if (unit_only_non_test or unit_only_test_files) and not extra_test_files:
            # Bidirectional check: if unit-only files carry init() or package-level var
            # side effects that disappear under integration, run the package whole.
            pkg_dir = Path(integ_pkg["Dir"])
            ast_report = ast_inspect_fn(
                pkg_dir,
                [],
                [],
                approved_stub_files,
                unit_only_non_test,
                unit_only_test_files,
            )
            if not ast_report.get("safe_to_filter", False):
                plan.append(
                    {
                        "pkg": import_path,
                        "mode": "whole",
                        "reason": f"unit-only init/var side effect: {ast_report.get('fallback_reason', 'unsafe')}",
                    }
                )
            continue

        if not extra_test_files:
            continue

        if import_path != service_pkg:
            plan.append(
                {
                    "pkg": import_path,
                    "mode": "whole",
                    "reason": f"{len(extra_test_files)} integration-delta test file(s)",
                }
            )
            continue

        # Large package (internal/service): combine Go's authoritative compiled
        # `-test.list` diff (integration minus unit) + AST-discovered delta
        # declarations (catches same-name different-implementation tests) +
        # AST transitive closure for audited !unit stubs. Any ambiguity falls
        # back safely to running the whole package.
        if backend_dir is None:
            raise RunnerError("backend_dir is required to plan filtered service integration tests")

        pkg_dir = Path(integ_pkg["Dir"])
        ast_report = ast_inspect_fn(
            pkg_dir,
            sorted(integ_test_files),
            extra_test_files,
            approved_stub_files,
            unit_only_non_test,
            unit_only_test_files,
            sorted(unit_test_files),
        )
        if not ast_report.get("safe_to_filter", False):
            plan.append(
                {
                    "pkg": import_path,
                    "mode": "whole",
                    "reason": f"fallback to whole package: {ast_report.get('fallback_reason', 'unsafe AST delta')}",
                }
            )
            continue

        if ast_report.get("ast_discovery_exact") is True and ast_report.get("integ_runnable_tests"):
            unit_runnable = set(ast_report.get("unit_runnable_tests") or [])
            integ_runnable = set(ast_report.get("integ_runnable_tests") or [])
            discovery_label = "Go-AST-verified"
        else:
            unit_runnable = list_runnable_fn(backend_dir, "unit", import_path)
            integ_runnable = list_runnable_fn(backend_dir, "integration", import_path)
            discovery_label = "Go-verified"
        delta_runnable = integ_runnable - unit_runnable
        # Intersect AST candidates with Go's authoritative integration runnable set
        # so aliased `import tt "testing"`, ordinary `TestMain(t *tt.T)`, and
        # same-name different-implementation tests are all included with zero false names.
        delta_declared = set(ast_report.get("delta_declared_tests") or []) & integ_runnable
        consumer_tests = set(ast_report.get("consumer_tests") or []) & integ_runnable

        selected_names = delta_runnable | delta_declared | consumer_tests
        if not selected_names:
            plan.append(
                {
                    "pkg": import_path,
                    "mode": "whole",
                    "reason": "fallback to whole package because delta + stub analysis yielded zero runnable tests",
                }
            )
            continue

        regex = build_anchored_regex(selected_names)
        if len(regex.encode("utf-8")) > MAX_RUN_REGEX_BYTES:
            plan.append(
                {
                    "pkg": import_path,
                    "mode": "whole",
                    "reason": "fallback to whole package because filtered regex exceeded safety byte budget",
                }
            )
            continue

        consumer_files = ast_report.get("consumer_files") or []
        delta_only_union = delta_runnable | delta_declared
        reason = (
            f"{len(delta_only_union)} {discovery_label} integration delta test(s)"
            + (
                f" + {len(consumer_tests - delta_only_union)} AST-tracked !unit-stub consumer test(s) across {len(consumer_files)} file(s)"
                if (consumer_tests - delta_only_union)
                else ""
            )
        )
        plan.append(
            {
                "pkg": import_path,
                "mode": "filtered",
                "regex": regex,
                "test_count": len(selected_names),
                "delta_count": len(delta_only_union),
                "consumer_count": len(consumer_tests - delta_only_union),
                "reason": reason,
            }
        )

    if scope == "all" and not plan:
        raise RunnerError("integration planner produced an empty target list")
    return plan


def verify_shard_sets(
    all_names: set[str],
    shard_sets: list[set[str]],
) -> None:
    """Fail closed unless shard sets are non-empty, pairwise disjoint, and sum to all_names."""
    if not all_names:
        raise RunnerError("full runnable test set is empty")
    if not shard_sets:
        raise RunnerError("shard_sets is empty")

    union: set[str] = set()
    for idx, shard in enumerate(shard_sets):
        if not shard:
            raise RunnerError(f"service shard {idx} matched zero runnable tests")
        overlap = union & shard
        if overlap:
            sample = sorted(overlap)[:5]
            raise RunnerError(
                f"service shard {idx} overlaps earlier shards ({len(overlap)} tests, e.g. {sample})"
            )
        union |= shard

    missing = all_names - union
    extra = union - all_names
    if missing or extra:
        raise RunnerError(
            f"service shard coverage mismatch: missing={len(missing)} ({sorted(missing)[:5]}), "
            f"extra={len(extra)} ({sorted(extra)[:5]})"
        )


def verify_service_shards_with_go(backend_dir: Path) -> dict[str, Any]:
    """Compile internal/service test binary once and verify all shards via Go's own RE2 engine."""
    with tempfile.TemporaryDirectory(prefix="sub2api-shard-verify-") as tmpdir:
        bin_path = Path(tmpdir) / "service.test"
        compile_proc = subprocess.run(
            ["go", "test", "-tags=unit", "-c", "-o", str(bin_path), "./internal/service"],
            cwd=backend_dir,
            text=True,
            capture_output=True,
            check=False,
        )
        if compile_proc.returncode != 0:
            raise RunnerError(
                f"failed to compile internal/service test binary:\n{compile_proc.stdout}\n{compile_proc.stderr}"
            )

        def run_list(pattern: str) -> set[str]:
            proc = subprocess.run(
                [str(bin_path), "-test.list", pattern],
                cwd=backend_dir / "internal" / "service",
                text=True,
                capture_output=True,
                check=False,
            )
            if proc.returncode != 0:
                raise RunnerError(
                    f"service.test -test.list {pattern!r} failed:\n{proc.stderr.strip()}"
                )
            return filter_runnable_list_lines(proc.stdout)

        all_names = run_list(".")
        shard_sets = [run_list(pat) for pat in SERVICE_SHARD_PATTERNS]
        verify_shard_sets(all_names, shard_sets)
        return {
            "total": len(all_names),
            "counts": [len(s) for s in shard_sets],
            "fuzz_count": sum(1 for n in all_names if n.startswith("Fuzz")),
            "example_count": sum(1 for n in all_names if n.startswith("Example")),
        }


def _run_cmd(cmd: list[str], cwd: Path, dry_run: bool) -> None:
    printable = " ".join(cmd)
    print(f"+ {printable}", flush=True)
    if dry_run:
        return
    proc = subprocess.run(cmd, cwd=cwd, check=False)
    if proc.returncode != 0:
        raise SystemExit(proc.returncode)


def run_unit_other(backend_dir: Path, dry_run: bool) -> None:
    unit_pkgs = _go_list_packages(backend_dir, "unit")
    all_paths = sorted(pkg["ImportPath"] for pkg in unit_pkgs if "ImportPath" in pkg)
    if SERVICE_PKG not in all_paths:
        raise RunnerError(f"expected {SERVICE_PKG} in unit package list")
    if CMD_SERVER_PKG not in all_paths:
        raise RunnerError(f"expected {CMD_SERVER_PKG} in unit package list")

    other_pkgs = [p for p in all_paths if p not in {SERVICE_PKG, CMD_SERVER_PKG}]
    if not other_pkgs:
        raise RunnerError("unit-other resolved zero packages")

    print(
        f"Running unit-other: {len(other_pkgs)} packages + {CMD_SERVER_PKG} "
        f"(deferring {SUBPROCESS_MATRIX_TEST} to integration)",
        flush=True,
    )
    _run_cmd(["go", "test", "-tags=unit", *other_pkgs], backend_dir, dry_run)
    _run_cmd(
        [
            "go",
            "test",
            "-tags=unit",
            "-skip",
            f"^{SUBPROCESS_MATRIX_TEST}$",
            CMD_SERVER_PKG,
        ],
        backend_dir,
        dry_run,
    )


def run_service_shard(
    backend_dir: Path,
    shard: int,
    total: int,
    verify_shards: bool,
    dry_run: bool,
) -> None:
    if total != len(SERVICE_SHARD_PATTERNS):
        raise RunnerError(
            f"expected --total={len(SERVICE_SHARD_PATTERNS)}, got {total}"
        )
    if shard < 0 or shard >= total:
        raise RunnerError(f"--shard must be in [0, {total - 1}], got {shard}")

    if verify_shards:
        summary = verify_service_shards_with_go(backend_dir)
        print(
            f"Verified service shard completeness via Go RE2: total={summary['total']} "
            f"counts={summary['counts']} fuzz={summary['fuzz_count']} examples={summary['example_count']}",
            flush=True,
        )

    pattern = SERVICE_SHARD_PATTERNS[shard]
    print(f"Running internal/service shard {shard}/{total - 1}: -run {pattern!r}", flush=True)
    _run_cmd(
        ["go", "test", "-tags=unit", "-run", pattern, "./internal/service"],
        backend_dir,
        dry_run,
    )


def run_integration(
    backend_dir: Path,
    dry_run: bool,
    exclude_cmd_server: bool = False,
    scope: str = "all",
) -> None:
    unit_pkgs = _go_list_packages(backend_dir, "unit")
    integ_pkgs = _go_list_packages(backend_dir, "integration")
    plan = plan_integration_targets(
        unit_pkgs,
        integ_pkgs,
        backend_dir=backend_dir,
        include_cmd_server=not exclude_cmd_server,
        scope=scope,
    )

    whole_pkgs = [entry["pkg"] for entry in plan if entry["mode"] == "whole"]
    filtered_entries = [entry for entry in plan if entry["mode"] == "filtered"]

    if not plan:
        print(f"No integration delta targets in scope '{scope}'; skipping.", flush=True)
        return

    print(f"Planned {len(plan)} integration target(s):", flush=True)
    for entry in plan:
        extra = f" ({entry['test_count']} tests)" if entry["mode"] == "filtered" else ""
        print(f"  - {entry['pkg']} [{entry['mode']}{extra}]: {entry['reason']}", flush=True)

    if whole_pkgs:
        _run_cmd(["go", "test", "-tags=integration", *whole_pkgs], backend_dir, dry_run)
    for entry in filtered_entries:
        _run_cmd(
            ["go", "test", "-tags=integration", "-run", entry["regex"], entry["pkg"]],
            backend_dir,
            dry_run,
        )


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--backend-dir",
        default=str(Path(__file__).resolve().parents[2] / "backend"),
        help="Path to the Go backend module directory",
    )
    parser.add_argument("--dry-run", action="store_true", help="Print planned commands without executing")

    sub = parser.add_subparsers(dest="command", required=True)
    sub.add_parser("unit-other", help="Run all unit packages except internal/service")

    shard_p = sub.add_parser("service-shard", help="Run one internal/service unit shard")
    shard_p.add_argument("--shard", required=True, type=int)
    shard_p.add_argument("--total", required=True, type=int)
    shard_p.add_argument(
        "--verify-shards",
        action="store_true",
        help="Verify all shard regexes cover 100%% of Go -test.list output with zero overlap",
    )

    sub.add_parser("verify-shards", help="Verify internal/service shard completeness only")
    integ_p = sub.add_parser(
        "integration",
        help="Run integration-delta packages/tests without duplicating pure unit tests",
    )
    integ_p.add_argument(
        "--exclude-cmd-server",
        action="store_true",
        help="Exclude cmd/server when it runs in a dedicated parallel CI job",
    )
    integ_p.add_argument(
        "--scope",
        choices=("all", "service-only", "non-service"),
        default="all",
        help="Limit integration execution to a disjoint subset of packages for parallel CI jobs",
    )
    return parser.parse_args(argv)


def main(argv: list[str] | None = None) -> int:
    args = parse_args(sys.argv[1:] if argv is None else argv)
    backend_dir = Path(args.backend_dir).resolve()
    try:
        if not (backend_dir / "go.mod").is_file():
            raise RunnerError(f"backend go.mod not found under {backend_dir}")
        if args.command == "unit-other":
            run_unit_other(backend_dir, dry_run=args.dry_run)
        elif args.command == "service-shard":
            run_service_shard(
                backend_dir,
                shard=args.shard,
                total=args.total,
                verify_shards=args.verify_shards,
                dry_run=args.dry_run,
            )
        elif args.command == "verify-shards":
            summary = verify_service_shards_with_go(backend_dir)
            print(
                f"Verified service shard completeness via Go RE2: total={summary['total']} "
                f"counts={summary['counts']} fuzz={summary['fuzz_count']} examples={summary['example_count']}",
                flush=True,
            )
        elif args.command == "integration":
            run_integration(
                backend_dir,
                dry_run=args.dry_run,
                exclude_cmd_server=args.exclude_cmd_server,
                scope=args.scope,
            )
    except RunnerError as exc:
        print(f"go_ci_test_runner error: {exc}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
