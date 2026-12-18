#!/usr/bin/env python3
"""Unit tests for Router.ready() health classification in sub2api-release-router.py."""

import importlib.util
from pathlib import Path
import unittest


MODULE_PATH = Path(__file__).resolve().parents[1] / "sub2api-release-router.py"
SPEC = importlib.util.spec_from_file_location("sub2api_release_router", MODULE_PATH)
assert SPEC is not None and SPEC.loader is not None
router_mod = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(router_mod)


class StubRouter(router_mod.Router):
    def __init__(self, csv_body: str) -> None:
        self._csv_body = csv_body

    def cli(self, command: str) -> str:
        assert command == "show stat"
        return self._csv_body


def make_csv(
    status: str,
    check_status: str,
    check_code: str,
    addr: str = "172.20.0.6:8080",
    hrsp_5xx: int = 0,
    econ: int = 0,
    eresp: int = 0,
) -> str:
    return (
        "# pxname,svname,type,status,check_status,check_code,addr,hrsp_5xx,econ,eresp\n"
        f"app_blue,slot,2,UP,L7OK,200,172.20.0.4:8080,0,0,0\n"
        f"app_green,slot,2,{status},{check_status},{check_code},{addr},{hrsp_5xx},{econ},{eresp}\n"
    )


class ReleaseRouterReadyClassificationTest(unittest.TestCase):
    def test_healthy_slot_passes(self) -> None:
        StubRouter(make_csv("UP", "L7OK", "200")).ready("sub2api-green", "172.20.0.6")

    def test_address_mismatch_precedes_health_failure(self) -> None:
        with self.assertRaises(router_mod.RouterError) as ctx:
            StubRouter(make_csv("DOWN", "L7TOUT", "", addr="172.20.0.99:8080")).ready(
                "sub2api-green", "172.20.0.6"
            )
        self.assertEqual(
            str(ctx.exception),
            "HAProxy address does not match the running container for sub2api-green",
        )

    def test_known_transient_health_failures_use_exact_retryable_message(self) -> None:
        cases = (
            ("UP", "L7TOUT", ""),
            ("UP 1/2", "L7STS", "503"),
            ("DOWN", "L4CON", ""),
            ("DOWN 1/2", "L4TOUT", "0"),
            ("UP", "L7OK", "502"),
        )
        for status, check_status, check_code in cases:
            with self.subTest(status=status, check_status=check_status, check_code=check_code):
                with self.assertRaises(router_mod.RouterError) as ctx:
                    StubRouter(make_csv(status, check_status, check_code)).ready(
                        "sub2api-green", "172.20.0.6"
                    )
                self.assertEqual(
                    str(ctx.exception),
                    "private HAProxy health is not UP for sub2api-green",
                )

    def test_incomplete_health_fields_are_non_retryable(self) -> None:
        cases = (
            ("", "L7OK", "200"),
            ("UP", "", "200"),
            ("UP", "L7OK", ""),
            ("UP", "L7STS", ""),
            ("UP", "L7OK", "abc"),
            ("UP", "L7TOUT", "nan"),
        )
        for status, check_status, check_code in cases:
            with self.subTest(status=status, check_status=check_status, check_code=check_code):
                with self.assertRaises(router_mod.RouterError) as ctx:
                    StubRouter(make_csv(status, check_status, check_code)).ready(
                        "sub2api-green", "172.20.0.6"
                    )
                self.assertEqual(
                    str(ctx.exception),
                    "incomplete HAProxy health stats for sub2api-green",
                )

    def test_unrecognized_or_maintenance_states_are_non_retryable(self) -> None:
        cases = (
            ("MAINT", "L7OK", "200"),
            ("DRAIN", "L7OK", "200"),
            ("NOLB", "L7OK", "200"),
            ("MYSTERY", "L7OK", "200"),
            ("UP", "MYSTERY", "200"),
        )
        for status, check_status, check_code in cases:
            with self.subTest(status=status, check_status=check_status, check_code=check_code):
                with self.assertRaises(router_mod.RouterError) as ctx:
                    StubRouter(make_csv(status, check_status, check_code)).ready(
                        "sub2api-green", "172.20.0.6"
                    )
                self.assertEqual(
                    str(ctx.exception),
                    "unrecognized HAProxy health state for sub2api-green",
                )

    def test_change_and_shutdown_source_reject_changed_error_baseline(self) -> None:
        from unittest import mock

        class MutableStubRouter(StubRouter):
            def __init__(self, csv_sequence: list[str], intent: dict[str, object], route_val: int) -> None:
                self._seq = list(csv_sequence)
                self._intent = intent
                self._route_val = route_val
                self.published: list[str] = []
                self.route = Path("/tmp/route.map")
                self.intent = Path("/tmp/intent.json")

            def cli(self, command: str) -> str:
                if command == "show stat":
                    return self._seq.pop(0) if len(self._seq) > 1 else self._seq[0]
                raise AssertionError(f"unexpected HAProxy mutation command: {command}")

            def read_intent(self) -> dict[str, object]:
                return dict(self._intent)

            def converged(self) -> int:
                return self._route_val

            def disk(self) -> int:
                return self._route_val

            def publish(self, path: Path, content: str) -> None:
                self.published.append(f"{path.name}:{content.strip()}")

        # 5xx injected right after change()'s internal ready() check must abort before route publication.
        change_router = MutableStubRouter(
            [
                make_csv("UP", "L7OK", "200", hrsp_5xx=0),
                make_csv("UP", "L7OK", "200", hrsp_5xx=1),
            ],
            {"source": "sub2api-blue", "target": "sub2api-green", "prepared": True, "exposed": True, "incident": "none"},
            route_val=50,
        )
        with mock.patch.object(router_mod, "require_lock"):
            with self.assertRaises(router_mod.RouterError) as ctx:
                change_router.change(50, 100, expected_errors="0 0 0")
        self.assertEqual(str(ctx.exception), "canary error count changed before route update")
        self.assertEqual(change_router.published, [])

        # 5xx injected right after shutdown_source()'s internal ready() check must abort before session shutdown.
        shutdown_router = MutableStubRouter(
            [
                make_csv("UP", "L7OK", "200", hrsp_5xx=0),
                make_csv("UP", "L7OK", "200", hrsp_5xx=1),
            ],
            {"source": "sub2api-blue", "target": "sub2api-green", "prepared": True, "exposed": True, "incident": "INC-1"},
            route_val=100,
        )
        with mock.patch.object(router_mod, "require_lock"):
            with self.assertRaises(router_mod.RouterError) as ctx:
                shutdown_router.shutdown_source(expected_errors="0 0 0")
        self.assertEqual(str(ctx.exception), "canary error count changed before disconnecting source")


if __name__ == "__main__":
    unittest.main()
