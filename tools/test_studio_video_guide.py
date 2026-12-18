"""Run the copyable video-guide shell examples with jq and a local, fake curl."""

import json
import os
import re
import subprocess
import tempfile
import unittest
from pathlib import Path


GUIDE = (Path(__file__).resolve().parents[1]
         / "frontend/src/features/studio-ui/guides/video.md").read_text()
BLOCKS = re.findall(r"^```sh\n(.*?)^```$", GUIDE, re.MULTILINE | re.DOTALL)
READ, = (b for b in BLOCKS if '"$TURTLE_API_BASE/models"' in b)
SUBMIT, = (b for b in BLOCKS if '"$TURTLE_API_BASE/videos"' in b and "--data-binary" in b)
MOCK = '''
curl() {
  case " $* " in
    *" $EXPECTED_API/models "*) printf '%s' "$FIXTURE";;
    *" $EXPECTED_API/videos "*) cat >> "$POSTS"; printf '\\n' >> "$POSTS";;
    *) return 64;;
  esac
}
'''


class TestVideoGuide(unittest.TestCase):
    def test_catalogue_to_paid_request(self):
        h3, muse, kling, wan, wan_prime, wan27 = (
            "minimax/h3",
            "muse-video",
            "kling-video-v3",
            "wan/wan3.0-video",
            "wan/wan3.0-video-prime",
            "wan/wan2.7-t2v",
        )
        horizontal = "1344x768"
        catalog = {"data": [{"id": m} for m in (h3, muse, kling, wan, wan_prime, wan27)]}
        read_block = READ.replace("{{GATEWAY_V1}}", "https://fixture.invalid/v1")
        for name, model_id, size, seconds, accepted in [
            ("H3", h3, horizontal, "5", True),
            ("Muse default 6s", muse, "16:9", "", True),
            ("Muse explicit 30s", muse, "21:9", "30", True),
            ("Kling", kling, "1280x720", "5", True),
            ("Wan 3.0 explicit", wan, "1920x1080", "5", True),
            ("Wan 3.0 Prime explicit", wan_prime, "1280x720", "5", True),
            ("Wan 2.7 T2V explicit", wan27, "1280x720", "5", True),
            ("unknown model", "minimax/h3-fast", horizontal, "5", False),
            ("H3 rejected 4s text 1344x768", h3, horizontal, "4", False),
            ("Muse below min rejected", muse, "16:9", "3", False),
            ("Muse above max rejected", muse, "16:9", "31", False),
            ("Muse fractional rejected", muse, "16:9", "6.5", False),
            ("fractional duration rejected", h3, horizontal, "5.5", False),
            ("empty duration rejected for H3", h3, horizontal, "", False),
        ]:
            with self.subTest(name=name), tempfile.TemporaryDirectory() as d:
                posts = Path(d) / "posts.ndjson"
                inputs = dict(PATH=os.environ["PATH"],
                              EXPECTED_API="https://fixture.invalid/v1",
                              TURTLE_VIDEO_API_KEY="sk-fixture-only", MODEL=model_id, SIZE=size,
                              VIDEO_SECONDS=seconds, PROMPT='two "clouds"\nin motion',
                              FIXTURE=json.dumps(catalog), POSTS=str(posts))
                res = subprocess.run(["/bin/sh", "-eu", "-c", MOCK + read_block + "\n" + SUBMIT],
                                     env=inputs, capture_output=True, text=True, timeout=5)
                if not accepted:
                    self.assertNotEqual(res.returncode, 0)
                    self.assertFalse(posts.exists(), "invalid inputs must never reach curl /videos")
                    continue
                self.assertEqual(res.returncode, 0, res.stderr)
                if model_id == muse:
                    expected = dict(model=model_id, prompt=inputs["PROMPT"], aspect_ratio=size,
                                    duration=6 if not seconds else int(seconds))
                else:
                    expected = dict(model=model_id, prompt=inputs["PROMPT"], size=size, seconds=int(seconds))
                self.assertEqual([json.loads(line) for line in posts.read_text().splitlines()], [expected])


if __name__ == "__main__":
    unittest.main()
