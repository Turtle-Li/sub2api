import importlib.util
import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import patch


SCRIPT = Path(__file__).resolve().parents[1] / "sub2api-memory-pressure.py"
SPEC = importlib.util.spec_from_file_location("sub2api_memory_pressure", SCRIPT)
memory = importlib.util.module_from_spec(SPEC)
sys.modules[SPEC.name] = memory
SPEC.loader.exec_module(memory)


class MemoryPressureTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.proc = Path(temp.name)
        self.write("meminfo", "MemTotal: 1951744 kB\nMemAvailable: 1000000 kB\nSwapTotal: 2096128 kB\nSwapFree: 12000 kB\n")
        self.write("vmstat", "pgpgin 201\npswpin 2211\npswpout 3333\n")
        self.write("pressure/memory", "some avg10=0.00 avg60=0.00 avg300=0.00 total=87\nfull avg10=0.00 avg60=0.00 avg300=0.00 total=10\n")

    def write(self, name, content):
        target = self.proc / name
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(content)

    def measure(self, *, update=None):
        def sleep(_seconds):
            if update:
                update()

        with patch.object(memory.time, "sleep", side_effect=sleep), patch.object(memory.time, "monotonic", side_effect=[10.0, 11.0]):
            return memory.measure(self.proc)

    def test_residual_swap_is_not_pressure(self):
        readings = self.measure()
        self.assertGreater(readings["swap_used_mib"], 2000)
        self.assertEqual(memory.pressure_reasons(readings, 768), [])

    def test_two_measurements_and_three_independent_pressure_reasons(self):
        def incoming_pressure():
            self.write("meminfo", "MemTotal: 1951744 kB\nMemAvailable: 450560 kB\nSwapTotal: 2096128 kB\nSwapFree: 9000 kB\n")
            self.write("vmstat", "pswpin 2450\npswpout 3650\n")
            self.write("pressure/memory", "some avg10=2.00 avg60=0.00 avg300=0.00 total=2087\nfull avg10=1.03 avg60=0.00 avg300=0.00 total=104\n")

        readings = self.measure(update=incoming_pressure)
        self.assertEqual(readings["mem_available_min_mib"], 440)
        self.assertEqual(readings["swap_in_pages_per_second"], 239)
        self.assertEqual(readings["swap_out_pages_per_second"], 317)
        self.assertEqual(memory.pressure_reasons(readings, 768), ["insufficient_mem_available", "memory_psi", "active_swap"])
        self.assertEqual(memory.pressure_reasons(readings, 400), ["memory_psi", "active_swap"])

    def test_swap_in_vs_swap_out_thresholds(self):
        # Moderate cold-page swap-in without swap-out is not active swap pressure.
        def moderate_swap_in():
            self.write("vmstat", "pswpin 2511\npswpout 3333\n")

        readings = self.measure(update=moderate_swap_in)
        self.assertEqual(readings["swap_in_pages_per_second"], 300)
        self.assertEqual(readings["swap_out_pages_per_second"], 0)
        self.assertEqual(memory.pressure_reasons(readings, 400), [])

        # Heavy swap-in thrashing still triggers active_swap.
        def heavy_swap_in():
            self.write("vmstat", "pswpin 3100\npswpout 3333\n")

        self.write("vmstat", "pswpin 2211\npswpout 3333\n")
        readings = self.measure(update=heavy_swap_in)
        self.assertEqual(memory.pressure_reasons(readings, 400), ["active_swap"])

        # Active swap-out eviction at >=128 pages/s still triggers active_swap.
        def active_swap_out():
            self.write("vmstat", "pswpin 2211\npswpout 3461\n")

        self.write("vmstat", "pswpin 2211\npswpout 3333\n")
        readings = self.measure(update=active_swap_out)
        self.assertEqual(memory.pressure_reasons(readings, 400), ["active_swap"])

    def test_advance_switch_stage_floor(self):
        policy = memory.validate_policy({"before-start": 600, "before-switch": 400})
        self.assertEqual(memory.stage_floor(policy, "before-start"), 600)
        self.assertEqual(memory.stage_floor(policy, "before-switch"), 400)
        self.assertEqual(memory.stage_floor(policy, "advance-switch"), 256)
        self.assertEqual(memory.pressure_reasons({"mem_available_min_mib": 300, "psi_some_avg10_percent": 0.1,
                                                  "psi_full_avg10_percent": 0.0, "swap_in_pages_per_second": 0.0,
                                                  "swap_out_pages_per_second": 0.0},
                                                 memory.stage_floor(policy, "advance-switch")), [])
        self.assertEqual(memory.pressure_reasons({"mem_available_min_mib": 240, "psi_some_avg10_percent": 0.1,
                                                  "psi_full_avg10_percent": 0.0, "swap_in_pages_per_second": 0.0,
                                                  "swap_out_pages_per_second": 0.0},
                                                 memory.stage_floor(policy, "advance-switch")), ["insufficient_mem_available"])

    def test_missing_or_malformed_evidence_is_not_a_pass(self):
        for name, bad in (("vmstat", "pswpin 4\n"), ("pressure/memory", "some avg10=NaN\n"), ("meminfo", "MemAvailable: 8 MiB\n")):
            with self.subTest(name=name):
                baseline = (self.proc / name).read_text()
                self.write(name, bad)
                with self.assertRaises(ValueError):
                    memory.snapshot(self.proc)
                self.write(name, baseline)
        with self.assertRaisesRegex(ValueError, "counter reset"):
            self.measure(update=lambda: self.write("vmstat", "pswpin 5\npswpout 6\n"))

    def test_policy_has_strict_schema_and_floors(self):
        self.assertEqual(memory.validate_policy({"before-start": 768, "before-switch": 400})["before-start"], 768)
        for bad in (None, {}, {"before-start": True, "before-switch": 400}, {"before-start": 768, "before-switch": 399},
                    {"before-start": 500, "before-switch": 500}, {"before-start": "768", "before-switch": 400}):
            with self.subTest(policy=bad), self.assertRaises(ValueError):
                memory.validate_policy(bad)
        with self.assertRaisesRegex(ValueError, "duplicate"):
            json.loads('{"before-start": 3, "before-start": 7}', object_pairs_hook=memory.unique_keys)
        (self.proc / "policy").symlink_to(self.proc / "meminfo")
        with self.assertRaises(OSError):
            memory.load_policy(self.proc / "policy")

    def test_policy_loader_bounds_bytes_and_rejects_unsafe_mode(self):
        path = self.proc / "owned-policy"
        body = b'{"before-start":768,"before-switch":400}'
        path.write_bytes(body)
        path.chmod(0o644)
        with self.assertRaisesRegex(ValueError, "root:root"):
            memory.load_policy(path)
        # CI normally runs without root; simulate only the verified metadata.
        metadata = SimpleNamespace(st_uid=0, st_gid=0, st_mode=0o100640)
        with patch.object(memory.os, "fstat", return_value=metadata):
            self.assertEqual(memory.load_policy(path), {"before-start": 768, "before-switch": 400})
            path.write_bytes(body + b" " * 4096)
            with self.assertRaisesRegex(ValueError, "too large"):
                memory.load_policy(path)

    def test_container_cgroup_is_bound_to_the_inspected_generation(self):
        identity = "a" * 64
        fixture = f"sys/fs/cgroup/system.slice/docker-{identity}.scope"
        self.write("81/cgroup", f"0::/system.slice/docker-{identity}.scope\n")
        self.write("82/cgroup", "0::/wrong.scope\n")
        self.write(f"{fixture}/memory.current", "12582912\n")
        self.write(f"{fixture}/memory.stat", "anon 8388608\nfile 3145728\npgfault 42\n")
        self.write(f"{fixture}/memory.events", "low 0\noom 2\noom_kill 1\n")
        self.write(f"{fixture}/memory.swap.current", "2097152\n")
        response = subprocess.CompletedProcess([], 1,
            f"/sub2api-blue {identity} 81\n/sub2api-candidate-caddy {identity} 82\n/other {identity} 81\n"
            f"/sub2api-release-proxy {identity} 81\n/sub2api-green {identity} 0\n",
            "intentionally absent slots")
        with patch.object(memory.subprocess, "run", return_value=response):
            actual = memory.container_memory(self.proc, self.proc / "sys/fs/cgroup")
        expected = {"current_mib": 12, "anon_mib": 8, "file_mib": 3, "oom": 2, "oom_kill": 1, "swap_mib": 2}
        self.assertEqual(actual, {"sub2api-blue": expected, "sub2api-release-proxy": expected,
                                  "sub2api-candidate-caddy": {"status": "unavailable"}})


if __name__ == "__main__":
    unittest.main()
