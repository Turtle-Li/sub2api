#!/usr/bin/env bash
# On the trusted operator, not on the secondary: check an exact Actions run.
# Optional private inbox receives a non-executable binary; there is no activation.
set -euo pipefail
die() { printf 'Standby receipt refused: %s\n' "$1" >&2; exit 1; }
[[ $# == 3 || $# == 4 ]] || die 'usage: receive-release.sh RUN_ID AWS_SERVING_COMMIT AWS_BINARY_SHA256 [PRIVATE_INBOX]'
run=$1 rev=$2 serving_digest=$3
[[ $run =~ ^[1-9][0-9]{0,14}$ && $rev =~ ^[0-9a-f]{40}$ && $serving_digest =~ ^[0-9a-f]{64}$ ]] || die 'invalid run, full AWS commit or serving binary digest'
repo=Turtle-Li/sub2api
api() { GH_PROMPT_DISABLED=1 gh api --hostname github.com --method GET "repos/$repo/actions/$1"; }
base=runs/$run
attempt=$(api "$base" | jq -er --argjson run "$run" --arg rev "$rev" --arg repo "$repo" '
  select(.id==$run and .repository.full_name==$repo and .head_repository.full_name==$repo
    and .repository.id==1291417754 and .head_repository.id==.repository.id
    and .workflow_id==314624607 and .path==".github/workflows/sub2api-production-deploy.yml"
    and .event=="workflow_dispatch" and .head_branch=="main" and .head_sha==$rev
    and .status=="completed" and .conclusion=="success") | .run_attempt') || die 'not a successful owner production run for the serving commit'
[[ $attempt =~ ^[1-9][0-9]{0,4}$ ]] || die 'invalid attempt'
# Retrying only the verifier can reuse the successful primary job in this run.
# Never accept an older successful build over a later failed/skipped primary job.
api "$base/jobs?filter=all&per_page=100" | jq -e --argjson run "$run" --argjson attempt "$attempt" --arg rev "$rev" '
  def success: .status=="completed" and .conclusion=="success";
  def did($name): [.steps[] | select(.name==$name) | success]==[true];
  def one_success: length==1 and (.[0] | success);
  select(.total_count==(.jobs|length)) | [.jobs[] | select(.run_id==$run and .head_sha==$rev)] as $jobs |
  ($jobs | map(select(.name=="Build verified image and optionally deploy" and (.run_attempt>=1 and .run_attempt<=$attempt)))
    | group_by(.run_attempt) | last // [] | one_success and (.[0] | did("Upload image and start verified blue-green release") and did("Pass executable to the independent standby verification job")))
  and ($jobs | map(select(.name=="Verify restricted standby candidate (no host activation)" and .run_attempt==$attempt))
    | one_success and (.[0] | did("Smoke the actual candidate without a database or upstream") and did("Publish the checked bundle for an idle standby")))' >/dev/null || die 'missing successful primary activation or same-attempt verification'
name=standby-verified-$rev-$attempt
metadata=$(api "$base/artifacts?name=$name&per_page=100" | jq -er --arg name "$name" --arg rev "$rev" --argjson run "$run" '
  select(.total_count==(.artifacts|length)) | [.artifacts[] | select(.name==$name)] | select(length==1) | .[0]
  | select(.expired==false and .workflow_run.id==$run and .workflow_run.repository_id==1291417754
    and .workflow_run.head_repository_id==1291417754 and .workflow_run.head_branch=="main" and .workflow_run.head_sha==$rev
    and (.digest|type=="string" and test("^sha256:[0-9a-f]{64}$"))
    and (.size_in_bytes|type=="number" and .>0 and .<=268435456)) | [.id,.size_in_bytes,.digest] | @tsv') || die 'no unique, unexpired verified artifact bound to this run'
IFS=$'\t' read -r artifact bytes digest <<< "$metadata"
[[ $artifact =~ ^[1-9][0-9]{0,14}$ && $bytes =~ ^[1-9][0-9]{0,8}$ && $digest =~ ^sha256:[0-9a-f]{64}$ ]] || die 'invalid authenticated artifact metadata'
if [[ $# == 3 ]]; then
  printf 'Eligible: run=%s attempt=%s artifact=%s archive=%s (metadata only)\n' "$run" "$attempt" "$artifact" "$digest"; exit 0
fi
inbox=$4; umask 077
[[ $inbox == /* && -d $inbox && -O $inbox && ! -L $inbox ]] || die 'use an existing private inbox owned by this operator'
perm=$(stat -c '%a' "$inbox" 2>/dev/null || stat -f '%Lp' "$inbox")
[[ $perm == 700 ]] || die 'private inbox must be mode 0700'
tmp=$(mktemp -d "$inbox/.verified.XXXXXXXX"); trap 'rm -rf -- "$tmp"' EXIT
(ulimit -f 524288; api "artifacts/$artifact/zip" > "$tmp/artifact.zip") || die 'artifact download failed'
python3 -I - "$tmp" "$rev" "$bytes" "${digest#sha256:}" "$serving_digest" "$inbox" <<'PY'
import gzip, hashlib, os, re, shutil, sys, zipfile
from pathlib import Path

work, rev, size, digest, serving_digest, inbox = sys.argv[1:]; work = Path(work)
def check(ok, error):
    if not ok: raise ValueError(error)
def sha(file):
    with file.open('rb') as f: return hashlib.file_digest(f, 'sha256').hexdigest()
try:
    source = work / 'artifact.zip'
    check(source.stat().st_size == int(size) and sha(source) == digest, 'download does not match GitHub archive digest/size')
    with zipfile.ZipFile(source) as z:
        check(sorted(z.namelist()) == ['REVISION', 'SHA256SUMS', 'sub2api.gz'], 'unexpected bundle layout')
        check(z.getinfo('REVISION').file_size == 41 and z.read('REVISION') == (rev+'\n').encode(), 'wrong bundled revision')
        check(z.getinfo('SHA256SUMS').file_size <= 256 and 0 < z.getinfo('sub2api.gz').file_size <= 256<<20, 'invalid bundle member size')
        sums = re.fullmatch(rb'([a-f0-9]{64})  sub2api\n([a-f0-9]{64})  sub2api\.gz\n', z.read('SHA256SUMS'))
        check(sums, 'invalid checksum manifest')
        check(sums[1].decode() == serving_digest, 'not the binary independently observed on the primary')
        gz = work / 'compressed'
        with z.open('sub2api.gz') as src, gz.open('xb') as dst: shutil.copyfileobj(src, dst, 1<<20)
    check(sha(gz) == sums[2].decode(), 'compressed checksum mismatch')
    binary = work / 'sub2api'
    with gzip.open(gz, 'rb') as src, binary.open('xb') as dst:
        while chunk := src.read(1<<20):
            check(dst.tell()+len(chunk) <= 512<<20, 'binary too large'); dst.write(chunk)
        check(dst.tell() > 0, 'empty binary'); dst.flush(); os.fsync(dst.fileno())
    h = sums[1].decode(); check(sha(binary) == h, 'executable checksum mismatch')
    binary.chmod(0o400); dest = Path(inbox) / f'sub2api-{rev}-{h}'
    try: os.link(binary, dest)  # atomic no-replace, on the inbox filesystem
    except FileExistsError:
        check(not dest.is_symlink() and dest.is_file() and dest.stat().st_mode & 0o777 == 0o400 and sha(dest)==h, 'existing inbox file differs')
    print(f'Staged only: {dest}')
except (OSError, EOFError, ValueError, zipfile.BadZipFile) as exc:
    sys.exit(f'Standby receipt refused: {exc}')
PY
printf 'Receipt: run=%s attempt=%s artifact=%s archive=%s; no transfer or activation.\n' "$run" "$attempt" "$artifact" "$digest"
