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
READ, = (b for b in BLOCKS if '"$API/models"' in b)
SUBMIT, = (b for b in BLOCKS if '"$API/jobs"' in b and "--data-binary" in b)
MOCK = '''
curl() {
  case " $* " in
    *" $EXPECTED_API/models "*) printf '%s' "$FIXTURE";;
    *" $EXPECTED_API/jobs "*) cat >> "$POSTS"; printf '\\n' >> "$POSTS";;
    *) return 64;;
  esac
}
'''


class TestVideoGuide(unittest.TestCase):
    def test_catalogue_to_paid_request(self):
        def model(name, size, quotes, **extra):
            return dict(id=name, sizes=[size], quote_id="confirmed", quotes=quotes,
                        duration_mode="selectable", **extra)

        h3, muse, kling, wan = "minimax/h3", "muse-video", "kling-video-v3", "wan/wan3.0-video"
        horizontal = "1344x768"
        catalog = {"data": {"items": [
            model(h3, horizontal, {"4": .60, "5": .75}),
            {**model(muse, "16:9", {"6": .36}), "duration_mode": "automatic", "default_seconds": 6},
            model(kling, "1280x720", {"5": 1}),
            model(wan, "1920x1080", {"5": .8, "6": 1}, size_quotes={"1920x1080": {"5": 1.5}}),
        ]}}
        read_block = READ.replace("{{GATEWAY_V1}}", "https://fixture.invalid/v1")
        for name, model_id, size, seconds, quote, accepted in [
            ("H3", h3, horizontal, "5", "confirmed", True),
            ("Muse automatic", muse, "16:9", "", "confirmed", True),
            ("Kling", kling, "1280x720", "5", "confirmed", True),
            ("Wan explicit tier", wan, "1920x1080", "5", "confirmed", True),
            ("historical Fast only", "minimax/h3-fast", horizontal, "5", "confirmed", False),
            ("H3 rejected text combination", h3, horizontal, "4", "confirmed", False),
            ("changed quote", h3, horizontal, "5", "old", False),
            ("unknown size", h3, "portrait", "5", "confirmed", False),
            ("missing tier price", wan, "1920x1080", "6", "confirmed", False),
            ("unpriced duration", kling, "1280x720", "8", "confirmed", False),
            ("Muse custom seconds", muse, "16:9", "6", "confirmed", False),
            ("fractional duration", h3, horizontal, "5.5", "confirmed", False),
        ]:
            with self.subTest(name=name), tempfile.TemporaryDirectory() as d:
                posts = Path(d) / "posts.ndjson"
                inputs = dict(PATH=os.environ["PATH"],
                              EXPECTED_API="https://fixture.invalid/v1/media/video",
                              SUB2_VIDEO_API_KEY="sk-fixture-only", MODEL=model_id, SIZE=size,
                              VIDEO_SECONDS=seconds, QUOTE=quote, PROMPT='two "clouds"\nin motion',
                              REQUEST_ID="64e1c7b5-613b-4ec6-b2cc-2b01fa3e55ff",
                              FIXTURE=json.dumps(catalog), POSTS=str(posts))
                res = subprocess.run(["/bin/sh", "-eu", "-c", MOCK + read_block + "\n" + SUBMIT],
                                     env=inputs, capture_output=True, text=True, timeout=5)
                if not accepted:
                    self.assertNotEqual(res.returncode, 0)
                    self.assertFalse(posts.exists(), "invalid inputs must never reach curl /jobs")
                    continue
                self.assertEqual(res.returncode, 0, res.stderr)
                expected = dict(model=model_id, size=size, quote_id=quote, prompt=inputs["PROMPT"],
                                request_id=inputs["REQUEST_ID"])
                if seconds:
                    expected["seconds"] = int(seconds)
                self.assertEqual([json.loads(line) for line in posts.read_text().splitlines()], [expected])


if __name__ == "__main__":
    unittest.main()
