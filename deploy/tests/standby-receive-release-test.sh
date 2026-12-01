#!/usr/bin/env bash
# No GitHub credentials, healthy primary, network or production binary required.
set -euo pipefail
receiver=$(cd "$(dirname "$0")/../standby" && pwd)/receive-release.sh
f=$(mktemp -d); trap 'rm -rf -- "$f"' EXIT
mkdir -m 700 "$f/bin" "$f/inbox"; export FIXTURE="$f" PATH="$f/bin:$PATH"
rev=0123456789abcdef0123456789abcdef01234567
cat > "$f/bin/gh" <<'SH'
#!/usr/bin/env bash
set -eu
[[ "$1 $2 $3 $4 $5" == 'api --hostname github.com --method GET' && $6 == repos/Turtle-Li/sub2api/actions/* ]]
cd "$FIXTURE"
case "$6" in
  */runs/19) cat run.json;;
  */runs/19/jobs\?filter=all\&per_page=100) cat jobs.json;;
  */runs/19/artifacts\?name=standby-verified-*\&per_page=100) cat artifacts.json;;
  */artifacts/31/zip) echo download >> calls; cat artifact.zip;;
  *) exit 98;;
esac
SH
chmod 700 "$f/bin/gh"
python3 -I - "$f" "$rev" <<'PY'
import gzip, hashlib, json, sys, zipfile
from pathlib import Path
p=Path(sys.argv[1]); rev=sys.argv[2]; sha=lambda b: hashlib.sha256(b).hexdigest()
binary=b'not an executable: receipt test only\n'; gz=gzip.compress(binary,mtime=0)
with zipfile.ZipFile(p/'artifact.zip','w') as z:
    z.writestr('sub2api.gz',gz); z.writestr('SHA256SUMS',f'{sha(binary)}  sub2api\n{sha(gz)}  sub2api.gz\n'); z.writestr('REVISION',rev+'\n')
repo={'full_name':'Turtle-Li/sub2api','id':1291417754}; ok={'status':'completed','conclusion':'success'}
def job(name,attempt,*steps):
    return dict(ok,name=name,run_attempt=attempt,run_id=19,head_sha=rev,steps=[dict(ok,name=n) for n in steps])
# A verifier-only rerun must keep the earlier primary job from this exact run.
jobs=[job('Build verified image and optionally deploy',1,'Upload image and start verified blue-green release','Pass executable to the independent standby verification job'),job('Verify restricted standby candidate (no host activation)',2,'Smoke the actual candidate without a database or upstream','Publish the checked bundle for an idle standby')]
data=(p/'artifact.zip').read_bytes(); a=dict(id=31,expired=False,name=f'standby-verified-{rev}-2',size_in_bytes=len(data),digest='sha256:'+sha(data),workflow_run=dict(id=19,head_sha=rev,head_branch='main',repository_id=1291417754,head_repository_id=1291417754))
for name,body in [('run',dict(ok,id=19,repository=repo,head_repository=repo,workflow_id=314624607,path='.github/workflows/sub2api-production-deploy.yml',event='workflow_dispatch',head_branch='main',head_sha=rev,run_attempt=2)),('jobs',dict(jobs=jobs,total_count=2)),('artifacts',dict(artifacts=[a],total_count=1))]:
    (p/f'{name}.json').write_text(json.dumps(body)); (p/f'{name}.original').write_text(json.dumps(body))
(p/'expected').write_bytes(binary)
(p/'serving.sha').write_text(sha(binary))
PY
serving=$(cat "$f/serving.sha")
receive() { bash "$receiver" 19 "$rev" "$serving" "$@"; }
reset_case() { for n in run jobs artifacts; do cp "$f/$n.original" "$f/$n.json"; done; }
reject_meta() {
  reset_case; jq "$2" "$f/$1.original" > "$f/$1.json"
  if receive "$f/inbox" > "$f/result" 2>&1; then echo "incorrectly admitted: $2" >&2; exit 1; fi
  [[ ! -e $f/calls ]]; grep -q 'Standby receipt refused' "$f/result"
}
receive | grep -q 'Eligible: run=19 attempt=2 artifact=31'; [[ ! -e $f/calls ]]
reject_meta run '.conclusion="failure"'
reject_meta run '.head_repository.full_name="other/sub2api"'
reject_meta run '.head_sha=("0"*40)'
reject_meta run '.workflow_id=7'
reject_meta jobs '.jobs[0].steps[0].conclusion="skipped"'
reject_meta jobs '.jobs[1].run_attempt=1'
reject_meta jobs '.jobs += [.jobs[0] | .run_attempt=2 | .conclusion="failure"] | .total_count=3'
reject_meta artifacts '.artifacts[0].workflow_run.id=20'
reject_meta artifacts '.artifacts[0].expired=true'
reject_meta artifacts '.artifacts[0].name="build-only"'
reject_meta artifacts '.artifacts+=.artifacts | .total_count=2'
reset_case; receive "$f/inbox" > "$f/result"; grep -q 'no transfer or activation' "$f/result"
files=("$f/inbox"/sub2api-*); [[ ${#files[@]} == 1 && ! -x ${files[0]} ]]; cmp "$f/expected" "${files[0]}"
receive "$f/inbox" > /dev/null; cmp "$f/expected" "${files[0]}"
mkdir -m 700 "$f/bad"; jq '.artifacts[0].digest=("sha256:" + ("0"*64))' "$f/artifacts.original" > "$f/artifacts.json"
if receive "$f/bad" > "$f/result" 2>&1; then exit 1; fi
[[ -z $(ls -A "$f/bad") ]]; grep -q 'does not match GitHub' "$f/result"
reset_case; if bash "$receiver" 19 "$rev" "$(printf '%064d' 0)" "$f/bad" > "$f/result" 2>&1; then exit 1; fi
[[ -z $(ls -A "$f/bad") ]]; grep -q 'independently observed on the primary' "$f/result"
# Even a matching outer receipt must not publish a release whose inner binary is wrong.
python3 -I - "$f" <<'PY'
import gzip,hashlib,json,sys,zipfile
from pathlib import Path
p=Path(sys.argv[1]); a=p/'artifact.zip'
with zipfile.ZipFile(a) as z: members={n:z.read(n) for n in z.namelist()}
members['sub2api.gz']=gzip.compress(b'different binary',mtime=0)
members['SHA256SUMS']=members['SHA256SUMS'].splitlines()[0]+b'\n'+hashlib.sha256(members['sub2api.gz']).hexdigest().encode()+b'  sub2api.gz\n'
with zipfile.ZipFile(a,'w') as z:
    for n,b in members.items(): z.writestr(n,b)
d=a.read_bytes(); meta=json.loads((p/'artifacts.original').read_text()); meta['artifacts'][0].update(digest='sha256:'+hashlib.sha256(d).hexdigest(),size_in_bytes=len(d)); (p/'artifacts.json').write_text(json.dumps(meta))
PY
if receive "$f/bad" > "$f/result" 2>&1; then exit 1; fi
[[ -z $(ls -A "$f/bad") ]]; grep -q 'executable checksum mismatch' "$f/result"
printf '%s\n' 'standby receipt: same-run retry, successful immutable staging, idempotence, and 14 refusal cases passed'
