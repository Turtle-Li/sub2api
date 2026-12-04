#!/usr/bin/env python3
"""Copy only the three authored monitor V3 tables between frozen Core and Ext.

Freeze the Core writer, pause Ext maintenance writes, and verify backups before
invoking the copy. The probe table, synchronized mirrors and Core settings are
never copied. Uses the rewards migrator's redacting psql transport (including
SUB2_MIGRATE_PSQL_CONTAINER). Use DSN environment variables to avoid shell argv.
"""
import hashlib
import json
import os
import sys
import tempfile
from contextlib import ExitStack
from pathlib import Path

if __package__:
    from . import migrate_sub2ext_rewards as common
else:
    import migrate_sub2ext_rewards as common

TABLES = (
    common.Table("channel_monitor_v3_config", ("id",)),
    common.Table("channel_monitor_v3_categories", ("id",), serial=True),
    common.Table("channel_monitor_v3_components", ("id",), serial=True),
)
COLUMNS = {
    TABLES[0].name: "id version interval_minutes cells availability_range down_error_rate degraded_error_rate degraded_ttft_ms min_requests ignored_error_categories featured_component_id footer_note updated_by updated_at public_enabled group_probe".split(),
    TABLES[1].name: "id name description sort_order created_at updated_at".split(),
    TABLES[2].name: "id category_id name description group_id model degraded_ttft_ms show_multiplier visibility enabled sort_order created_at updated_at".split(),
}
# Core migration 267's singleton seed with the group_probe default from 268.
# Omit the installation and heartbeat clock, not any operator-owned field.
SEED_COLUMNS = ",".join(common.ident(c) for c in COLUMNS[TABLES[0].name] if c != "updated_at")
SEED_FINGERPRINT = hashlib.sha256(
    b'1\t1\t5\t90\t7d\t0.2000\t0.0500\t10000\t1\t{authentication,client_cancelled,content_policy,context_limit,group_access,model_unsupported,not_found,quota_or_balance}\t\\N\t\t\\N\tf\t{"groups": [], "enabled": false}\n'
).hexdigest()
SETTINGS = "SET LOCAL search_path=pg_catalog,public; SET LOCAL TimeZone='UTC'; SET LOCAL DateStyle='ISO, YMD'; SET LOCAL IntervalStyle='postgres';"


def projections(src, dst):
    out = {}
    for table in TABLES:
        a, b = common.metadata(src, table), common.metadata(dst, table)
        if a != b or set(a) != set(COLUMNS[table.name]):
            raise common.MigrationError(f"{table.name}: unexpected shared PostgreSQL columns or types")
        out[table.name] = ",".join(common.ident(c) for c in COLUMNS[table.name])
    return out


def has_core_group_fk(db):
    rows = db.query("""SELECT 1 FROM pg_constraint
        WHERE conrelid='public.channel_monitor_v3_components'::regclass
          AND contype='f' AND confrelid=to_regclass('public.groups')
          AND conkey=ARRAY[(SELECT attnum FROM pg_attribute
            WHERE attrelid=conrelid AND attname='group_id')];""", "identify Core and Ext schema")
    return rows == ["1"]


def guard_target(db):
    for table in TABLES:
        n = int(db.query(f"SELECT count(*) FROM {common.relation(table)};", f"inspect {table.name} occupancy")[0])
        if n == 0:
            continue
        if table == TABLES[0] and n == 1 and common.measure(db, table, SEED_COLUMNS) == {"rows": 1, "sha256": SEED_FINGERPRINT}:
            continue
        raise common.MigrationError(f"target {table.name} contains non-seed data; use --truncate-target only after backup and review")


def migrate(args, report):
    all_tables = ",".join(common.relation(t) for t in TABLES)
    truncate_order = ",".join(common.relation(t) for t in reversed(TABLES))
    begin = "BEGIN ISOLATION LEVEL REPEATABLE READ" + (" READ ONLY;" if args.verify_only else ";") + SETTINGS
    with ExitStack() as stack:
        src = stack.enter_context(common.Psql(args.source_dsn, "source"))
        dst = stack.enter_context(common.Psql(args.target_dsn, "target"))
        src.command(begin, "start source snapshot")
        if not args.verify_only:
            src.command(f"LOCK TABLE {all_tables} IN SHARE MODE NOWAIT;", "lock frozen source")
        dst.command(begin, "start target snapshot")
        if not args.verify_only:
            # A different DSN for the same DB cannot acquire this conflicting lock.
            dst.command(f"LOCK TABLE {all_tables} IN ACCESS EXCLUSIVE MODE NOWAIT;", "lock frozen target and exclude aliased database")
        cols = projections(src, dst)
        reverse = args.direction == "ext-to-core"
        if has_core_group_fk(src) != (not reverse) or has_core_group_fk(dst) != reverse:
            raise common.MigrationError("Core group foreign key appears on the wrong side; check --direction")
        if not args.verify_only:
            if not args.truncate_target:
                guard_target(dst)
            dst.command(f"TRUNCATE TABLE {truncate_order} RESTART IDENTITY RESTRICT;", "truncate only the three approved tables")
        # Config can reference the featured component and must be copied last.
        for t in (TABLES[1], TABLES[2], TABLES[0]):
            projection = cols[t.name]
            if args.verify_only:
                expected = common.measure(src, t, projection)
            else:
                with tempfile.TemporaryFile() as spool:
                    expected = common.measure(src, t, projection, spool=spool)
                    dst.command(f"COPY {common.relation(t)} ({projection}) FROM STDIN;", f"copy {t.name}", upload=spool)
            report["tables"][t.name] = {"source": expected}

        def verify(field):
            bad = []
            for t in TABLES:
                entry = report["tables"][t.name]
                entry[field] = common.measure(dst, t, cols[t.name])
                if entry[field] != entry["source"]:
                    bad.append(t.name)
            if bad:
                raise common.MigrationError(f"{field} row count or checksum mismatch: {', '.join(bad)}")

        if not args.verify_only:
            verify("target_before_commit")
            for t in TABLES:
                if not t.serial:
                    continue
                rel = common.relation(t)
                seq = f"pg_get_serial_sequence('{rel}','id')"
                if dst.query(f"SELECT {seq} IS NOT NULL;", f"inspect {t.name} sequence") != ["t"]:
                    raise common.MigrationError(f"target: no owned sequence for {t.name}.id")
                # Transactional ALTER SEQUENCE RESTART handles empty tables and failed copies.
                maximum = int(dst.query(f"SELECT COALESCE(max(id),0) FROM {rel};", f"inspect {t.name} maximum")[0])
                next_id = max(1, maximum + 1)
                dst.command(f"""DO $sequence$ BEGIN
                    EXECUTE format('ALTER SEQUENCE %s RESTART WITH %s', {seq}, {next_id});
                    END $sequence$;""", f"align {t.name} sequence")
                report["tables"][t.name]["target_next_id"] = next_id
            report["target_commit"] = "unknown"
            dst.command("COMMIT;", "commit target (if connection lost, verify before retry)")
            report["target_commit"] = "confirmed"
            dst.command("BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;" + SETTINGS, "start post-commit verification")
        verify("target")


def main(argv=None):
    parser = common.SafeArgumentParser(description=__doc__)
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
    except common.MigrationError as exc:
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
