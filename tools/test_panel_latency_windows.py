import json
import unittest

from panel_latency_windows import summarize


class PanelWindows(unittest.TestCase):
    def test_keep_confirmation_and_optional_columns_separate_from_main_requests(self):
        def line(method, path, ms, status):
            event = dict(
                component="http.access",
                method=method,
                path=path,
                latency_ms=ms,
                status_code=status,
            )
            return "2026-12-01T01:00:11Z " + json.dumps(event)

        result = summarize(
            [
                line("PATCH", "/api/v1/admin/settings/purchase-entries", 18, 200),
                line("GET", "/api/v1/admin/settings/purchase-entries", 7, 200),
                line("POST", "/api/v1/admin/accounts/list-runtime", 10001, 503),
                line("GET", "/api/v1/admin/accounts", 62, 200),
                line("GET", "/api/v1/admin/settings/general", 12, 200),
                line("PATCH", "/api/v1/admin/settings/general", 19, 200),
            ]
        )
        self.assertEqual(result["routes"]["accounts"]["at_least_10s"], 0)
        self.assertEqual(result["routes"]["account_columns"]["5xx"], 1)
        self.assertEqual(result["routes"]["save_entries"]["p95_ms"], 18)
        self.assertEqual(result["routes"]["verify_entries"]["n"], 1)
        self.assertEqual(result["routes"]["general_settings"]["p95_ms"], 12)
        self.assertEqual(result["routes"]["save_general"]["n"], 1)

    def test_cross_minute_dedup_and_privacy(self):
        def record(stamp, method, path, ms, req):
            data = dict(
                component="http.access",
                method=method,
                path=path,
                latency_ms=ms,
                request_id=req,
                status_code=200,
                client_ip="private-client",
            )
            return f"2026-12-01T{stamp}Z console prefix\t{json.dumps(data)}"

        a = record(
            "00:01:02.123456789", "GET", "/api/v1/admin/accounts", 6000, "private-id"
        )
        b = record("00:01:00.000", "GET", "/api/v1/settings/public", 7000, "other-id")
        c = record("00:01:03.123", "GET", "/api/v1/auth/me", 3, "normal")
        result = summarize(
            [
                a,
                a,
                b,
                c,
                a.replace("/admin/accounts", "/admin/accounts?secret"),
                "invalid",
            ]
        )
        self.assertEqual(result["routes"]["accounts"]["n"], 1)
        mins = list(result["slow_windows_utc"].values())
        self.assertEqual(mins[0]["slow"], {"accounts": 1, "public_settings": 1})
        self.assertEqual(mins[1]["slow"], {"accounts": 1})
        self.assertEqual(mins[1]["completed"]["auth_me_control"], 1)
        self.assertNotIn("private", json.dumps(result))
