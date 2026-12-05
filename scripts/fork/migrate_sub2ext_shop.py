#!/usr/bin/env python3
"""Copy only the four shop business tables between frozen Core and Ext.

Freeze shop writes, stop Ext workers, drain in-flight work and verify backups
before copying. Use DSN environment variables to keep secrets out of shell argv.
Shared psql transport also supports SUB2_MIGRATE_PSQL_CONTAINER.
"""
import hashlib
import json
import os
import sys
import tempfile
from contextlib import ExitStack
from decimal import Decimal
from pathlib import Path
from uuid import uuid4

if __package__:
    from . import migrate_sub2ext_rewards as common
else:
    import migrate_sub2ext_rewards as common

TABLES = tuple(common.Table(name, ('id',), serial=True) for name in (
    'shop_products', 'shop_fulfillments', 'shop_notifications', 'shop_order_actions',
))
COLUMNS = {
    'shop_products': ('id name category summary description price_fen duration_value duration_unit fulfillment_mode '
                      'input_format input_url input_instructions guide_key enabled sort_order revision created_at '
                      'updated_at payment_actions sku_config delivery_config'),
    'shop_fulfillments': ('id order_id user_id product_id product_snapshot status revision input_revision '
                          'input_ciphertext input_account input_submitted_at delivery_ciphertext status_note '
                          'processed_by completed_at created_at updated_at'),
    'shop_notifications': ('id order_id event revision channel status attempts claim_token claimed_at next_attempt_at '
                           'error_kind sent_at created_at updated_at'),
    'shop_order_actions': ('id order_id action_key snapshot snapshot_hash deadline_at status attempts claim_revision '
                           'lease_until next_attempt_at error_kind compensation_reason receipt_ref result_kind '
                           'completed_at created_at updated_at'),
}
EXT_PRIVATE = ('public.ext_shop_checkout_intents', 'public.ext_shop_payment_mirror', 'public.ext_shop_sync_state')
SETTINGS = "SET LOCAL search_path=pg_catalog,public; SET LOCAL TimeZone='UTC'; SET LOCAL DateStyle='ISO, YMD'; SET LOCAL IntervalStyle='postgres';"


def reject_if(db, condition, phase, message):
    if db.query(f'SELECT EXISTS ({condition});', phase) == ['t']:
        raise common.MigrationError(message)


def guard_distinct(core, ext):
    # Session advisory locks are scoped to the database, including across DSN
    # aliases. No catalogue superuser privilege and no sentinel table writes.
    key = uuid4().int & ((1 << 63) - 1)
    sql = f'SELECT pg_catalog.pg_try_advisory_lock({key}::bigint);'
    if core.query(sql, 'establish database identity sentinel') != ['t'] or ext.query(sql, 'check database identity sentinel') != ['t']:
        raise common.MigrationError('Core and Ext must identify different databases (identity sentinel conflict)')


def guard_sides(core, ext):
    test = ' AND '.join(f"to_regclass('{name}') IS NOT NULL" for name in EXT_PRIVATE)
    if core.query(f'SELECT {test};', 'identify Core schema') != ['f'] or ext.query(f'SELECT {test};', 'identify Ext schema') != ['t']:
        raise common.MigrationError('Ext-owned tables are on the wrong side or absent; check --direction and schema')


def guard_leases(db, allow_stale):
    # Only the forward copy may allow demonstrably expired leases; the Core
    # notification worker's claim lease is two minutes. Null clocks fail closed.
    notification = "AND (claimed_at IS NULL OR claimed_at > NOW() - INTERVAL '2 minutes')" if allow_stale else ''
    action = 'AND (lease_until IS NULL OR lease_until > NOW())' if allow_stale else ''
    reject_if(db, f"SELECT 1 FROM public.shop_notifications WHERE status='SENDING' {notification}",
              'inspect notification leases', 'source has SENDING shop_notifications; freeze writers and drain leases first')
    reject_if(db, f"SELECT 1 FROM public.shop_order_actions WHERE status IN ('RUNNING','COMPENSATING') {action}",
              'inspect action leases', 'source has RUNNING or COMPENSATING shop_order_actions; drain actions first')


def transfer(src, select, dst, target, phase):
    with tempfile.TemporaryFile() as spool:
        for line in src.exchange(f'COPY ({select}) TO STDOUT;', phase=f'read {phase}'):
            spool.write(line)
        dst.command(f'COPY {target} FROM STDIN;', f'copy {phase}', upload=spool)


def guard_reverse(ext, core):
    reject_if(ext, 'SELECT 1 FROM public.ext_shop_payment_mirror WHERE pending_completion IS NOT NULL',
              'inspect pending completion', 'Ext has pending_completion; synchronize and drain before rollback')
    # Stream only join keys into transaction-local scratch tables. No persistent
    # writes to Core payment, identity, audit or idempotency data.
    core.command('''CREATE TEMP TABLE shop_rollback_fulfillments(order_id bigint,user_id bigint,status text) ON COMMIT DROP;
        CREATE TEMP TABLE shop_rollback_order_refs(order_id bigint) ON COMMIT DROP;
        CREATE TEMP TABLE shop_rollback_unbound(out_trade_no text) ON COMMIT DROP;''', 'stage rollback reference checks')
    transfer(ext, 'SELECT order_id,user_id,status FROM public.shop_fulfillments', core,
             'pg_temp.shop_rollback_fulfillments', 'fulfillment references')
    transfer(ext, 'SELECT order_id FROM public.shop_notifications UNION SELECT order_id FROM public.shop_order_actions', core,
             'pg_temp.shop_rollback_order_refs', 'notification and action references')
    transfer(ext, 'SELECT out_trade_no FROM public.ext_shop_checkout_intents WHERE bound_order_id IS NULL', core,
             'pg_temp.shop_rollback_unbound', 'unbound intents')
    reject_if(core, """SELECT 1 FROM pg_temp.shop_rollback_fulfillments f JOIN public.payment_orders p ON p.id=f.order_id
        WHERE p.order_type='manual_shop' AND p.status='PAID' AND f.status='WAITING_PAYMENT'""",
        'inspect unsynchronized paid orders', 'Core has unsynchronized PAID manual_shop orders; synchronize and drain before rollback')
    reject_if(core, '''SELECT 1 FROM pg_temp.shop_rollback_unbound i JOIN public.payment_orders p USING(out_trade_no)''',
              'inspect unbound checkout intents', 'Ext has an unbound checkout intent matching a Core order; synchronize and drain before rollback')
    reject_if(core, '''SELECT 1 FROM (
            SELECT order_id FROM pg_temp.shop_rollback_fulfillments UNION SELECT order_id FROM pg_temp.shop_rollback_order_refs
        ) r WHERE NOT EXISTS (SELECT 1 FROM public.payment_orders p WHERE p.id=r.order_id)''',
        'preflight order foreign keys', 'rollback foreign key precheck: Ext shop row references a missing Core payment_orders.id')
    reject_if(core, '''SELECT 1 FROM pg_temp.shop_rollback_fulfillments f
        WHERE NOT EXISTS (SELECT 1 FROM public.users u WHERE u.id=f.user_id)''',
        'preflight user foreign keys', 'rollback foreign key precheck: Ext fulfillment references a missing Core users.id')


def canonical_json(value):
    # Preserve arbitrary-precision JSONB numerics instead of rounding to binary
    # floats or conflating JSON numbers with strings. PG emits UTC timestamps
    # as ISO strings via row_to_json and the session TimeZone setting.
    if isinstance(value, Decimal):
        return str(value)
    if isinstance(value, dict):
        return '{' + ','.join(json.dumps(k) + ':' + canonical_json(value[k]) for k in sorted(value)) + '}'
    if isinstance(value, list):
        return '[' + ','.join(map(canonical_json, value)) + ']'
    return json.dumps(value, sort_keys=True, separators=(',', ':'))


def measure(db, table, columns):
    sha = hashlib.sha256()
    count = 0
    sql = f'SELECT row_to_json(r) FROM (SELECT {columns} FROM {common.relation(table)}) r ORDER BY r.id;'
    for line in db.exchange(sql, phase=f'checksum {table.name}'):
        # Parse all JSON numbers as Decimal (including large integers) so Python
        # never rounds them or enforces its int-to-string digit cap on JSONB.
        row = json.loads(line, parse_float=Decimal, parse_int=Decimal)
        sha.update(canonical_json(row).encode('ascii') + b'\n')
        count += 1
    return {'rows': count, 'sha256': sha.hexdigest()}


def align_sequence(db, table):
    rel = common.relation(table)
    seq = f"pg_get_serial_sequence('{rel}','id')"
    if db.query(f'SELECT {seq} IS NOT NULL;', f'inspect {table.name} sequence') != ['t']:
        raise common.MigrationError(f'target: no owned sequence for {table.name}.id')
    # RESTART IDENTITY gave the sequence transaction-local storage; setval on
    # that restarted sequence rolls back with the enclosing TRUNCATE.
    return int(db.query(f'''SELECT setval({seq},COALESCE(max(id),1),max(id) IS NOT NULL)
        + CASE WHEN max(id) IS NULL THEN 0 ELSE 1 END FROM {rel};''', f'align {table.name} sequence')[0])


def migrate(args, report):
    reverse = args.direction == 'ext-to-core'
    all_tables = ','.join(map(common.relation, TABLES))
    truncate_order = ','.join(map(common.relation, reversed(TABLES)))
    begin = 'BEGIN ISOLATION LEVEL REPEATABLE READ' + (' READ ONLY;' if args.verify_only else ';') + SETTINGS
    with ExitStack() as stack:
        src = stack.enter_context(common.Psql(args.source_dsn, 'source'))
        dst = stack.enter_context(common.Psql(args.target_dsn, 'target'))
        core, ext = (dst, src) if reverse else (src, dst)
        guard_distinct(core, ext)
        core.command(begin, 'start Core snapshot')
        ext.command(begin, 'start Ext snapshot')
        if not args.verify_only:
            # Same order in both directions. SHARE prevents Core payment/user
            # writes invalidating the reverse preflight, without modifying them.
            core.command(f'LOCK TABLE {all_tables} IN ACCESS EXCLUSIVE MODE NOWAIT;', 'lock frozen Core shop tables')
            if reverse:
                core.command('LOCK TABLE public.payment_orders,public.users IN SHARE MODE NOWAIT;', 'stabilize Core reference facts')
            ext.command(f"LOCK TABLE {all_tables},{','.join(EXT_PRIVATE)} IN ACCESS EXCLUSIVE MODE NOWAIT;", 'lock frozen Ext shop tables')
        guard_sides(core, ext)
        projections = {}
        for table in TABLES:
            cols = COLUMNS[table.name].split()
            a, b = common.metadata(src, table), common.metadata(dst, table)
            if a != b or set(a) != set(cols):
                raise common.MigrationError(f'{table.name}: unexpected shared PostgreSQL columns or types')
            projections[table.name] = ','.join(map(common.ident, cols))
        if not args.verify_only:
            guard_leases(src, args.allow_stale_leases)
            if reverse:
                guard_reverse(ext, core)
            if not args.truncate_target:
                for table in TABLES:
                    reject_if(dst, f'SELECT 1 FROM {common.relation(table)}', f'inspect {table.name} occupancy',
                              f'target {table.name} contains existing data; use --truncate-target only after backup and review')
            dst.command(f'TRUNCATE TABLE {truncate_order} RESTART IDENTITY RESTRICT;', 'truncate only the four business tables')

        for table in TABLES:
            rel, cols = common.relation(table), projections[table.name]
            report['tables'][table.name] = {'source': measure(src, table, cols)}
            if not args.verify_only:
                transfer(src, f'SELECT {cols} FROM {rel} ORDER BY id', dst, f'{rel} ({cols})', table.name)

        def verify(field):
            for table in TABLES:
                entry = report['tables'][table.name]
                entry[field] = measure(dst, table, projections[table.name])
                if entry[field] != entry['source']:
                    raise common.MigrationError(f'{table.name}: {field} row count or checksum mismatch')

        if not args.verify_only:
            verify('target_before_commit')
            for table in TABLES:
                report['tables'][table.name]['target_next_id'] = align_sequence(dst, table)
            if not reverse:
                ext.command('''TRUNCATE TABLE public.ext_shop_payment_mirror,public.ext_shop_checkout_intents RESTRICT;
                    INSERT INTO public.ext_shop_sync_state(singleton,last_updated_at,last_order_id,frontend_url)
                    VALUES(TRUE,NULL,0,'') ON CONFLICT (singleton) DO UPDATE
                    SET last_updated_at=NULL,last_order_id=0,frontend_url='';''', 'reset Ext private sync state')
            report['target_commit'] = 'unknown'
            dst.command('COMMIT;', 'commit target (if connection lost, verify before retry)')
            report['target_commit'] = 'confirmed'
            dst.command('BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;' + SETTINGS, 'start post-commit verification')
        verify('target')


def main(argv=None):
    parser = common.SafeArgumentParser(description=__doc__)
    parser.add_argument('--direction', required=True, choices=('core-to-ext', 'ext-to-core'))
    parser.add_argument('--source-dsn', default=os.getenv('SUB2_MIGRATE_SOURCE_DSN'))
    parser.add_argument('--target-dsn', default=os.getenv('SUB2_MIGRATE_TARGET_DSN'))
    parser.add_argument('--core-dsn', default=os.getenv('SUB2_MIGRATE_CORE_DSN'))
    parser.add_argument('--ext-dsn', default=os.getenv('SUB2_MIGRATE_EXT_DSN'))
    parser.add_argument('--verify-only', action='store_true')
    parser.add_argument('--truncate-target', action='store_true')
    parser.add_argument('--allow-stale-leases', action='store_true',
                        help='forward write only; confirm Core workers have stopped before allowing expired leases')
    parser.add_argument('--json-report', type=Path)
    args = parser.parse_args(argv)
    if args.core_dsn or args.ext_dsn:
        if not (args.core_dsn and args.ext_dsn) or args.source_dsn or args.target_dsn:
            parser.error('specify either the Core/Ext DSN pair or the source/target DSN pair, not both')
        args.source_dsn, args.target_dsn = ((args.core_dsn, args.ext_dsn) if args.direction == 'core-to-ext'
                                             else (args.ext_dsn, args.core_dsn))
    if not args.source_dsn or not args.target_dsn:
        parser.error('source and target DSNs are required (flags or SUB2_MIGRATE_{SOURCE,TARGET}_DSN)')
    if args.source_dsn == args.target_dsn:
        parser.error('source and target DSNs must identify different databases')
    if args.verify_only and args.truncate_target:
        parser.error('--verify-only cannot be combined with --truncate-target')
    if args.allow_stale_leases and (args.verify_only or args.direction != 'core-to-ext'):
        parser.error('--allow-stale-leases is only valid for a forward copy')
    report = {'direction': args.direction, 'verify_only': args.verify_only, 'verified': False,
              'target_commit': 'not_attempted', 'tables': {}}
    try:
        migrate(args, report)
        report['verified'] = True
    except common.MigrationError as exc:
        report['error'] = str(exc)
    except (OSError, KeyboardInterrupt, UnicodeError, ValueError):
        report['error'] = 'migration interrupted or local data/I/O failed; verify target before retrying'
    if args.json_report is not None:
        try:
            args.json_report.write_text(json.dumps(report, indent=2) + '\n', encoding='utf-8')
        except OSError:
            print('ERROR: could not write JSON report; verify target before retrying', file=sys.stderr)
            return 1
    if not report['verified']:
        print(f"ERROR: {report['error']} (target commit: {report['target_commit']})", file=sys.stderr)
        return 1
    for name, entry in report['tables'].items():
        print(f"{name}: {entry['target']['rows']} rows SHA-256 {entry['target']['sha256']}")
    return 0


if __name__ == '__main__':
    sys.exit(main())
