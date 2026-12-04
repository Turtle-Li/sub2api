#!/usr/bin/env python3
"""Move the 12 rewards tables after operators freeze writes and drain the Ext outbox.

Requires standard Python and psql. Without host psql set SUB2_MIGRATE_PSQL_CONTAINER
to an existing local Docker container with psql and reachability to both DSNs.
On Docker Desktop use host.docker.internal instead of 127.0.0.1 in those DSNs.
"""

import argparse
from contextlib import ExitStack
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
from typing import NamedTuple
from urllib.parse import parse_qsl, unquote, urlsplit
from uuid import uuid4


class Table(NamedTuple):
    name: str
    key: tuple[str, ...]
    ext_status: bool = False
    serial: bool = False


TABLES = (
    Table("reward_system_configs", ("id",)),
    Table("reward_daily_budgets", ("budget_date",)),
    Table("reward_checkin_networks", ("checkin_date", "network")),
    Table("user_reward_wallets", ("user_id",)),
    Table("user_checkin_records", ("id",), True, True),
    Table("user_farm_plots", ("user_id", "plot_index")),
    Table("user_minigame_records", ("user_id", "game_key")),
    Table("reward_activity_logs", ("id",), True, True),
    Table("reward_card_catalog", ("card_id",)),
    Table("user_card_wallets", ("user_id",)),
    Table("user_cards", ("user_id", "card_id")),
    Table("user_card_drop_events", ("id",), False, True),
)
# Fingerprints of the shipped migrations' seed rows only (timestamp defaults
# differ across installations). An edited target catalog/config needs explicit consent.
SEEDS = {
    "reward_system_configs": ("id,revision,config_json,updated_by", "", 1,
        "9edcdfe54db26f33b0f79398acffd756810c06a2e40512f5b13b8d321d26d232"),
    "reward_card_catalog": (
        "card_id,series_key,code,name,rarity,lore,sources,image_key,image_version,popout_mode,has_popout,sort_order,enabled",
        "WHERE created_at = updated_at", 75,
        "43df223aa8e5b84c699bfccda8dde29e36ae15b79794d9daced23cb29595c5b3"),
}
PG_OPTIONS = {
    "host": "PGHOST", "hostaddr": "PGHOSTADDR", "port": "PGPORT", "dbname": "PGDATABASE",
    "user": "PGUSER", "password": "PGPASSWORD", "passfile": "PGPASSFILE", "service": "PGSERVICE",
    "sslmode": "PGSSLMODE", "sslrootcert": "PGSSLROOTCERT", "sslcert": "PGSSLCERT", "sslkey": "PGSSLKEY",
    "sslcrl": "PGSSLCRL", "sslcrldir": "PGSSLCRLDIR",
    "sslnegotiation": "PGSSLNEGOTIATION", "channel_binding": "PGCHANNELBINDING",
    "target_session_attrs": "PGTARGETSESSIONATTRS", "connect_timeout": "PGCONNECT_TIMEOUT",
    "require_auth": "PGREQUIREAUTH", "gssencmode": "PGGSSENCMODE", "application_name": "PGAPPNAME",
}
# libpq key=value strings: quoted values and backslash escapes in either form.
KEY_VALUE = re.compile(r"\s*([a-z_]+)\s*=\s*(?:'((?:[^'\\]|\\.)*)'|((?:[^\s'\\]|\\.)*))(?=\s|$)")


class MigrationError(Exception):
    pass


def connection_env(dsn):
    """No secret in process argv; never echo the connection parser's input."""
    try:
        if dsn.startswith(("postgres://", "postgresql://")):
            uri = urlsplit(dsn)
            if uri.fragment or uri.path.startswith("//"):
                raise ValueError
            # Keep original host spelling (including percent-encoded socket paths).
            values = {key: val for key, val in (
                ("user", uri.username), ("password", uri.password), ("host", uri.hostname),
                ("port", str(uri.port) if uri.port else None), ("dbname", uri.path[1:] or None),
            ) if val is not None}
            values = {key: unquote(val, errors="strict") for key, val in values.items()}
            values.update(parse_qsl(uri.query, keep_blank_values=True, strict_parsing=True, errors="strict"))
        else:
            values = {}
            offset = 0
            while dsn[offset:].strip():
                match = KEY_VALUE.match(dsn, offset)
                if not match:
                    raise ValueError
                key, quoted, bare = match.groups()
                values[key] = re.sub(r"\\(.)", r"\1", bare if quoted is None else quoted)
                offset = match.end()
        if not values or any(key not in PG_OPTIONS or "\x00" in val for key, val in values.items()):
            raise ValueError
        # Use a copy, not a mutation of the running agent/operator environment.
        env = {key: val for key, val in os.environ.items() if not key.startswith("PG")}
        for key in ("PGPASSFILE", "PGSERVICEFILE", "PGSYSCONFDIR"):
            if key in os.environ:
                env[key] = os.environ[key]
        env.update(PGCONNECT_TIMEOUT="10", PGCLIENTENCODING="UTF8", PGAPPNAME="sub2ext-rewards-migration")
        env.update({PG_OPTIONS[key]: val for key, val in values.items()})
        return env
    except (ValueError, UnicodeError):
        raise MigrationError("invalid or unsupported PostgreSQL DSN (value redacted)") from None


def psql_command(env):
    args = ["psql", "-XqAtw", "-v", "ON_ERROR_STOP=1", "-v", "VERBOSITY=sqlstate"]
    container = os.getenv("SUB2_MIGRATE_PSQL_CONTAINER")
    if container:
        if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_.-]*", container):
            raise MigrationError("invalid SUB2_MIGRATE_PSQL_CONTAINER name")
        docker_env = [flag for key in sorted(env) if key.startswith("PG") for flag in ("-e", key)]
        return ["docker", "exec", "-i", *docker_env, container, *args]
    if shutil.which("psql"):
        return args
    raise MigrationError("psql not found; install the client or set SUB2_MIGRATE_PSQL_CONTAINER")


class Psql:
    """A single psql connection, with unambiguous framing around COPY text streams."""

    def __init__(self, dsn, side):
        self.side = side
        self.phase = "connect"
        env = connection_env(dsn)
        cmd = psql_command(env)
        self.errors = tempfile.TemporaryFile()
        try:
            self.proc = subprocess.Popen(cmd, env=env, stdin=subprocess.PIPE,
                                         stdout=subprocess.PIPE, stderr=self.errors)
        except OSError:
            self.errors.close()
            raise MigrationError(f"could not start psql for {side}") from None

    def __enter__(self):
        return self

    def __exit__(self, *_):
        # EOF with an open transaction is a rollback. Never send COMMIT here.
        try:
            self.proc.stdin.close()
        except BrokenPipeError:
            pass
        self.proc.stdout.close()
        try:
            self.proc.wait(timeout=5)
        except subprocess.TimeoutExpired:
            self.proc.kill()
            self.proc.wait()
        self.errors.close()

    def failure(self):
        self.proc.poll()
        self.errors.seek(0)
        codes = re.findall(rb"(?:ERROR|FATAL):\s+([0-9A-Z]{5})\b", self.errors.read())
        code = f" (SQLSTATE {codes[-1].decode()})" if codes else ""
        # libpq may echo DSN fragments and server DETAIL can include copied data.
        return MigrationError(f"{self.side}: {self.phase} failed{code}; PostgreSQL diagnostics redacted")

    def exchange(self, sql, *, phase, upload=None):
        self.phase = phase
        end = f"__sub2_rewards_{uuid4().hex}__".encode()
        try:
            self.proc.stdin.write(sql.encode() + b"\n")
            if upload is not None:
                upload.seek(0)
                shutil.copyfileobj(upload, self.proc.stdin)
                self.proc.stdin.write(b"\\.\n")
            self.proc.stdin.write(b"\\echo " + end + b"\n")
            self.proc.stdin.flush()
        except BrokenPipeError:
            raise self.failure() from None
        for line in self.proc.stdout:
            if line == end + b"\n":
                return
            yield line
        raise self.failure()

    def command(self, sql, phase, upload=None):
        for _ in self.exchange(sql, phase=phase, upload=upload):
            pass

    def query(self, sql, phase):
        return [line.decode().rstrip("\n") for line in self.exchange(sql, phase=phase)]


def ident(value):
    return '"' + value.replace('"', '""') + '"'


def relation(table):
    return "public." + ident(table.name)


def order(table):
    return ",".join(ident(col) + (' COLLATE "C"' if col in ("game_key", "card_id") else "") for col in table.key)


def measure(db, table, columns, condition="", spool=None):
    sql = f"COPY (SELECT {columns} FROM {relation(table)} {condition} ORDER BY {order(table)}) TO STDOUT;"
    sha = hashlib.sha256()
    count = 0
    for line in db.exchange(sql, phase=f"read {table.name}"):
        # COPY TEXT escapes embedded newlines, tabs, backslashes and NULL.
        sha.update(line)
        count += 1
        if spool is not None:
            spool.write(line)
    return {"rows": count, "sha256": sha.hexdigest()}


def metadata(db, table):
    rel = relation(table)
    columns = db.query(f"""
        SELECT json_build_array(a.attname, format_type(a.atttypid, a.atttypmod))
        FROM pg_attribute a JOIN pg_class c ON c.oid=a.attrelid
        WHERE c.oid='{rel}'::regclass AND c.relkind='r'
          AND NOT EXISTS (SELECT 1 FROM pg_inherits i WHERE i.inhparent=c.oid)
          AND a.attnum>0 AND NOT a.attisdropped ORDER BY a.attnum;
        """, f"inspect {table.name} columns")
    pk = db.query(f"""
        SELECT a.attname FROM pg_index i
        CROSS JOIN LATERAL unnest(i.indkey) WITH ORDINALITY k(attnum, n)
        JOIN pg_attribute a ON a.attrelid=i.indrelid AND a.attnum=k.attnum
        WHERE i.indrelid='{rel}'::regclass AND i.indisprimary AND k.n<=i.indnkeyatts ORDER BY k.n;
        """, f"inspect {table.name} primary key")
    if not columns or tuple(pk) != table.key:
        raise MigrationError(f"{db.side}: unexpected table or primary key for {table.name}")
    return dict(json.loads(col) for col in columns)


def shared_columns(db1, db2, table, reverse):
    src, dst = metadata(db1, table), metadata(db2, table)
    if table.ext_status:
        core, ext = (dst, src) if reverse else (src, dst)
        if "status" in core or ext.pop("status", None) != "character varying(24)":
            raise MigrationError(f"{table.name}: expected status only on extension side; check --direction")
    if src != dst:
        raise MigrationError(f"{table.name}: shared column names or PostgreSQL types differ")
    return ",".join(ident(col) for col in src)


def preflight_ext(db, report):
    jobs = db.query("""SELECT status || ':' || count(*) FROM public.ext_outbox_jobs
        WHERE kind='reward_grant' AND status IN ('pending','dead_letter','dead_letter_expired')
        GROUP BY status;""", "inspect extension reward outbox")
    counts = dict.fromkeys(("pending", "dead_letter", "dead_letter_expired"), 0)
    counts.update({k: int(v) for k, v in (row.split(":") for row in jobs)})
    report["reward_grant_outbox"] = counts
    if counts["dead_letter"] or counts["dead_letter_expired"]:
        print(f"WARNING: Ext reward-grant outbox contains {counts['dead_letter']} dead_letter and "
              f"{counts['dead_letter_expired']} dead_letter_expired receipts; reconcile against the Core ledger.", file=sys.stderr)
    pending_rows = {}
    for table in (t for t in TABLES if t.ext_status):
        pending_rows[table.name] = int(db.query(f"SELECT count(*) FROM {relation(table)} WHERE status='pending';",
                                               f"check pending {table.name}")[0])
    report["extension_pending_rows"] = pending_rows
    if counts["pending"] or any(pending_rows.values()):
        raise MigrationError(f"rollback blocked by pending rewards: reward_grant outbox={counts['pending']}, "
                             + ", ".join(f"{name}={n}" for name, n in pending_rows.items()))


def guard_target(db):
    for table in TABLES:
        n = int(db.query(f"SELECT count(*) FROM {relation(table)};", f"check target occupancy {table.name}")[0])
        if not n:
            continue
        seed = SEEDS.get(table.name)
        if seed:
            columns, condition, rows, sha256 = seed
            if n == rows and measure(db, table, columns, condition) == {"rows": n, "sha256": sha256}:
                continue
        raise MigrationError(f"target {table.name} contains existing non-seed data; use --truncate-target only after backup and review")


def migrate(args, report):
    reverse = args.direction == "ext-to-core"
    ext_only = "WHERE status = 'committed'"
    all_tables = ",".join(relation(t) for t in TABLES)
    dst_tables = ",".join(relation(t) for t in reversed(TABLES))
    settings = "SET LOCAL search_path=pg_catalog,public; SET LOCAL TimeZone='UTC'; SET LOCAL DateStyle='ISO, YMD'; SET LOCAL IntervalStyle='postgres';"
    with ExitStack() as stack:
        src = stack.enter_context(Psql(args.source_dsn, "source"))
        dst = stack.enter_context(Psql(args.target_dsn, "target"))
        src.command("BEGIN ISOLATION LEVEL REPEATABLE READ" + (" READ ONLY;" if args.verify_only else ";") + settings,
                    "start snapshot")
        if not args.verify_only:
            # Acquire in a single consistent order. This also prevents an aliased
            # DSN from truncating the source: target's exclusive lock would fail.
            extra = ",public.ext_outbox_jobs" if reverse else ""
            src.command(f"LOCK TABLE {all_tables}{extra} IN SHARE MODE NOWAIT;", "lock frozen source")
        dst.command("BEGIN ISOLATION LEVEL REPEATABLE READ" + (" READ ONLY;" if args.verify_only else ";") + settings,
                    "start snapshot")
        if not args.verify_only:
            dst.command(f"LOCK TABLE {all_tables} IN ACCESS EXCLUSIVE MODE NOWAIT;", "lock target (check freeze and distinct databases)")
        projection = {t.name: shared_columns(src, dst, t, reverse) for t in TABLES}
        if reverse:
            preflight_ext(src, report)
        if not args.verify_only:
            if not args.truncate_target:
                guard_target(dst)
            # RESTRICT never reaches tables outside this list. RESTART IDENTITY makes
            # subsequent setval changes on the restarted sequences rollback-safe.
            dst.command(f"TRUNCATE TABLE {dst_tables} RESTART IDENTITY RESTRICT;", "truncate approved target rewards tables")
        for t in TABLES:
            cols = projection[t.name]
            condition = ext_only if reverse and t.ext_status else ""
            if args.verify_only:
                expected = measure(src, t, cols, condition)
            else:
                with tempfile.TemporaryFile() as spool:
                    expected = measure(src, t, cols, condition, spool)
                    dst.command(f"COPY {relation(t)} ({cols}) FROM STDIN;", f"copy {t.name}", upload=spool)
            report["tables"][t.name] = {"source": expected}

        def verify(field):
            mismatched = []
            for t in TABLES:
                info = report["tables"][t.name]
                actual = measure(dst, t, projection[t.name], ext_only if not reverse and t.ext_status else "")
                info[field] = actual
                if info["source"] != actual:
                    mismatched.append(t.name)
            if mismatched:
                raise MigrationError(f"{field} row count or checksum mismatch: {', '.join(mismatched)}")

        if not args.verify_only:
            verify("target_before_commit")
            for t in (table for table in TABLES if table.serial):
                seq = f"pg_get_serial_sequence('{relation(t)}','id')"
                if dst.query(f"SELECT {seq} IS NOT NULL;", f"inspect {t.name} sequence") != ["t"]:
                    raise MigrationError(f"target: no owned sequence for {t.name}.id")
                dst.command(f"SELECT setval({seq}, GREATEST(COALESCE(MAX(id), 0), 1), MAX(id) IS NOT NULL) "
                            f"FROM {relation(t)};", f"align {t.name} sequence")
            report["target_commit"] = "unknown"
            dst.command("COMMIT;", "commit target (if connection lost, verify before retry)")
            report["target_commit"] = "confirmed"
            dst.command("BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;" + settings, "start post-commit verification")
        verify("target")


class SafeArgumentParser(argparse.ArgumentParser):
    def error(self, message):
        if message.startswith(("argument ", "unrecognized arguments:")):
            message = "invalid or unrecognized command-line argument (values redacted); see --help"
        super().error(message)


def main(argv=None):
    parser = SafeArgumentParser(description=__doc__)
    parser.add_argument("--direction", required=True, choices=("core-to-ext", "ext-to-core"))
    parser.add_argument("--source-dsn", default=os.getenv("SUB2_MIGRATE_SOURCE_DSN"))
    parser.add_argument("--target-dsn", default=os.getenv("SUB2_MIGRATE_TARGET_DSN"))
    parser.add_argument("--verify-only", action="store_true")
    parser.add_argument("--truncate-target", action="store_true")
    parser.add_argument("--json-report", type=Path)
    args = parser.parse_args(argv)
    if not args.source_dsn or not args.target_dsn:
        parser.error("source and target DSNs are required (flags or SUB2_MIGRATE_{SOURCE,TARGET}_DSN)")
    if args.source_dsn == args.target_dsn:
        parser.error("source and target DSNs must identify different databases")
    if args.verify_only and args.truncate_target:
        parser.error("--verify-only cannot be combined with --truncate-target")
    report = {"direction": args.direction, "verify_only": args.verify_only, "verified": False,
              "target_commit": "not_attempted", "tables": {}}
    try:
        migrate(args, report)
        report["verified"] = True
    except MigrationError as exc:
        report["error"] = str(exc)
    except (OSError, KeyboardInterrupt):
        report["error"] = "migration interrupted or local I/O failed; verify target before retrying"
    if args.json_report is not None:
        try:
            args.json_report.write_text(json.dumps(report, indent=2) + "\n", encoding="utf-8")
        except OSError:
            print("ERROR: could not write JSON report; verify target before retrying", file=sys.stderr)
            return 1
    if not report["verified"]:
        print(f"ERROR: {report['error']} (target commit: {report['target_commit']})", file=sys.stderr)
        return 1
    for name, entry in report["tables"].items():
        print(f"{name}: {entry['target']['rows']} rows SHA-256 {entry['target']['sha256']}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
