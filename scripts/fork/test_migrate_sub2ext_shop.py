import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import time
import unittest
from uuid import uuid4

from . import migrate_sub2ext_shop as m

ROOT = Path(__file__).resolve().parents[2]
CLI = ROOT / 'scripts/fork/migrate_sub2ext_shop.py'
PRODUCTS, FULFILLMENTS, NOTIFICATIONS, ACTIONS = (table.name for table in m.TABLES)


class ShopMigrationTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        network = 'sub2-shop-migrate-' + uuid4().hex[:12]
        subprocess.run(['docker', 'network', 'create', network], check=True, stdout=subprocess.DEVNULL)
        cls.addClassCleanup(subprocess.run, ['docker', 'network', 'rm', network], stdout=subprocess.DEVNULL)
        cls.containers = {side: f'{network}-{side}' for side in ('core', 'ext')}
        cls.dsns = {side: f'postgres://postgres@{name}/postgres' for side, name in cls.containers.items()}
        for name in cls.containers.values():
            subprocess.run(['docker', 'run', '-d', '--rm', '--name', name, '--network', network,
                            '-e', 'POSTGRES_HOST_AUTH_METHOD=trust', 'postgres:18-alpine'],
                           check=True, stdout=subprocess.DEVNULL)
            cls.addClassCleanup(subprocess.run, ['docker', 'rm', '-f', name], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            for _ in range(80):
                if not subprocess.run(['docker', 'exec', name, 'pg_isready', '-h', '127.0.0.1', '-U', 'postgres'],
                                      stdout=subprocess.DEVNULL).returncode:
                    break
                time.sleep(.25)
            else:
                raise RuntimeError('disposable PostgreSQL 18 was not ready')
        from unittest.mock import patch
        env = patch.dict(os.environ, SUB2_MIGRATE_PSQL_CONTAINER=cls.containers['ext'])
        env.start()
        cls.addClassCleanup(env.stop)
        cls.sql('core', '''CREATE TABLE users (id bigint primary key);
            CREATE TABLE payment_orders (id bigint primary key, out_trade_no varchar(64) unique, order_type text, status text);
            CREATE TABLE payment_audit_logs (id bigint primary key);
            CREATE TABLE idempotency_records (id bigint primary key);''')
        for name in ('265_manual_shop.sql', '266_shop_order_actions.sql', '274_shop_sku_config.sql', '275_shop_delivery_config.sql'):
            cls.sql('core', (ROOT / 'backend/migrations' / name).read_text())
        cls.sql('ext', (ROOT / 'services/sub2-ext/internal/migrations/004_shop.sql').read_text())
        for side in cls.dsns:
            if cls.sql(side, 'SHOW server_version_num;')[0][:2] != '18':
                raise RuntimeError('fixture must be PostgreSQL 18')

    @classmethod
    def sql(cls, side, query):
        with m.common.Psql(cls.dsns[side], side) as db:
            return db.query(query, 'shop migration fixture SQL')

    def setUp(self):
        tables = ','.join(t.name for t in m.TABLES)
        for side in ('core', 'ext'):
            self.sql(side, f'TRUNCATE {tables} RESTART IDENTITY RESTRICT;')
        self.sql('ext', '''TRUNCATE ext_shop_checkout_intents,ext_shop_payment_mirror,ext_shop_sync_state;
            INSERT INTO ext_shop_sync_state VALUES(TRUE,now(),888,'fixture-site');''')
        self.sql('core', '''TRUNCATE users,payment_orders,shop_fulfillments,shop_notifications,shop_order_actions,
            payment_audit_logs,idempotency_records RESTRICT;
            INSERT INTO users VALUES (7); INSERT INTO payment_audit_logs VALUES (31); INSERT INTO idempotency_records VALUES (42);
            INSERT INTO payment_orders VALUES (81,'paid-ref','manual_shop','PAID'), (82,'pending-ref','manual_shop','PENDING');''')

    def cli(self, *flags, reverse=False, want=0, ext_dsn=None):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / 'report.json'
            env = {k: v for k, v in os.environ.items() if k not in ('SUB2_MIGRATE_SOURCE_DSN', 'SUB2_MIGRATE_TARGET_DSN')}
            env.update(SUB2_MIGRATE_CORE_DSN=self.dsns['core'], SUB2_MIGRATE_EXT_DSN=ext_dsn or self.dsns['ext'])
            run = subprocess.run([sys.executable, str(CLI), '--direction', 'ext-to-core' if reverse else 'core-to-ext',
                                  '--json-report', str(path), *flags], env=env, capture_output=True, text=True, timeout=45)
            self.assertEqual(run.returncode, want, run.stderr + run.stdout)
            return json.loads(path.read_text()), run.stderr

    def seed(self, side):
        self.sql(side, r'''INSERT INTO shop_products(id,name,fulfillment_mode,sku_config,delivery_config,created_at)
          VALUES(51,'海','session_topup','{"z": 12345678901234567890.123456789, "nested": {"b":2, "a":[true,null]}}', '{}','2026-01-02 15:33:10.123456-08');
          INSERT INTO shop_fulfillments(id,order_id,user_id,product_id,product_snapshot,status,input_ciphertext,delivery_ciphertext)
          VALUES(61,81,7,51,'{"secret":"snapshot","value":null}', 'QUEUED', E'nonce\\input\tvalue', E'nonce\\delivery\nvalue');
          INSERT INTO shop_notifications(id,order_id,event,revision,channel) VALUES(71,81,'input_received',1,'email');
          INSERT INTO shop_order_actions(id,order_id,action_key,snapshot,snapshot_hash,deadline_at)
          VALUES(91,81,'fixture',E'{"raw":  true}\n','digest',now());''')

    def private_rows(self):
        self.sql('ext', '''INSERT INTO ext_shop_payment_mirror(order_id,out_trade_no,user_id,status,pay_amount,order_created_at,order_updated_at)
            VALUES(81,'paid-ref',7,'PAID',2,now(),now());
            INSERT INTO ext_shop_checkout_intents(out_trade_no,user_id,payment_type,product_id,product_revision,price_fen,product_snapshot)
            VALUES('pending-ref',7,'fixture',51,1,100,'{}');''')

    def facts(self):
        return self.sql('core', '''SELECT row_to_json(p) FROM payment_orders p ORDER BY id;
          SELECT id FROM users; SELECT id FROM payment_audit_logs; SELECT id FROM idempotency_records;''')

    def test_full_round_trip_ciphertext_json_and_sequences(self):
        self.seed('core')
        self.private_rows()
        before = self.facts()
        copied, _ = self.cli()
        self.assertEqual(list(copied['tables']), [PRODUCTS, FULFILLMENTS, NOTIFICATIONS, ACTIONS])
        for entry, next_id in zip(copied['tables'].values(), [52, 62, 72, 92]):
            self.assertEqual(entry['target'], entry['source'])
            self.assertEqual(entry['target_before_commit'], entry['source'])
            self.assertEqual(entry['target_next_id'], next_id)
        self.assertEqual(self.sql('ext', "SELECT last_updated_at IS NULL AND last_order_id=0 AND frontend_url='' FROM ext_shop_sync_state; SELECT count(*) FROM ext_shop_payment_mirror; SELECT count(*) FROM ext_shop_checkout_intents;"), ['t', '0', '0'])
        self.sql('ext', "UPDATE shop_fulfillments SET delivery_ciphertext='ext-encrypted-delivery'; UPDATE shop_products SET sku_config=sku_config || '{\"ext\":true}';")
        self.assertIn('contains existing data', self.cli(reverse=True, want=1)[0]['error'])
        self.assertTrue(self.cli('--truncate-target', reverse=True)[0]['verified'])
        self.assertTrue(self.cli('--verify-only', reverse=True)[0]['verified'])
        self.assertEqual(before, self.facts())
        self.assertEqual(self.sql('core', "SELECT sku_config->'nested'->'a' FROM shop_products; SELECT delivery_ciphertext FROM shop_fulfillments; SELECT input_ciphertext LIKE '%input%' FROM shop_fulfillments;"), ['[true, null]', 'ext-encrypted-delivery', 't'])
        self.assertEqual(self.sql('core', f"SELECT nextval('{PRODUCTS}_id_seq'),nextval('{FULFILLMENTS}_id_seq'),nextval('{NOTIFICATIONS}_id_seq'),nextval('{ACTIONS}_id_seq');"), ['52|62|72|92'])

    def test_empty_and_alias_and_lock_contention(self):
        self.seed('core')
        result, stderr = self.cli('--truncate-target', ext_dsn=self.dsns['core'] + '?application_name=do-not-print', want=1)
        self.assertIn('different databases', result['error'])
        self.assertNotIn('do-not-print', stderr)
        self.assertEqual(self.sql('core', 'SELECT id FROM shop_products;'), ['51'])
        with m.common.Psql(self.dsns['ext'], 'Ext fixture locker') as db:
            db.command('BEGIN; LOCK ext_shop_sync_state IN ROW EXCLUSIVE MODE;', 'hold concurrent writer')
            self.assertIn('SQLSTATE 55P03', self.cli(want=1)[0]['error'])
        self.sql('core', 'TRUNCATE shop_fulfillments,shop_products RESTART IDENTITY RESTRICT;')
        self.assertTrue(self.cli()[0]['verified'])
        self.assertEqual(self.sql('ext', f'SELECT last_value,is_called FROM {PRODUCTS}_id_seq;'), ['1|f'])

    def test_leases_block_both_directions_and_only_expired_can_be_allowed_forward(self):
        for side in ('core', 'ext'):
            self.seed(side)
        for reverse in (False, True):
            side = 'ext' if reverse else 'core'
            for table, status in [(NOTIFICATIONS, 'SENDING'), (ACTIONS, 'RUNNING'), (ACTIONS, 'COMPENSATING')]:
                with self.subTest(reverse=reverse, status=status):
                    self.sql(side, f"UPDATE {table} SET status='{status}';")
                    self.assertIn(status, self.cli('--truncate-target', reverse=reverse, want=1)[0]['error'])
                    self.sql(side, f"UPDATE {table} SET status='PENDING';")
        self.sql('core', "UPDATE shop_notifications SET status='SENDING',claimed_at=now();")
        self.assertIn('SENDING', self.cli('--truncate-target','--allow-stale-leases', want=1)[0]['error'])
        self.sql('core', "UPDATE shop_notifications SET claimed_at=now()-interval '3 minutes'; UPDATE shop_order_actions SET status='RUNNING',lease_until=now()-interval '1 second';")
        self.assertTrue(self.cli('--truncate-target','--allow-stale-leases')[0]['verified'])

    def test_reverse_blocks_each_sync_and_foreign_key_hazard_before_mutation(self):
        self.seed('core')
        self.seed('ext')
        self.sql('core', "UPDATE shop_products SET name='preserve'; SELECT setval('shop_products_id_seq',301);")
        self.private_rows()
        self.sql('ext', "UPDATE ext_shop_checkout_intents SET bound_order_id=82;")
        before = self.facts()
        for setup, undo, message in [
            ("UPDATE ext_shop_payment_mirror SET pending_completion='{}';", 'UPDATE ext_shop_payment_mirror SET pending_completion=NULL;', 'pending_completion'),
            ("UPDATE shop_fulfillments SET status='WAITING_PAYMENT';", "UPDATE shop_fulfillments SET status='QUEUED';", 'unsynchronized PAID'),
            ('UPDATE ext_shop_checkout_intents SET bound_order_id=NULL;', 'UPDATE ext_shop_checkout_intents SET bound_order_id=82;', 'unbound checkout intent'),
            *[(f'UPDATE {tab} SET order_id=999;', f'UPDATE {tab} SET order_id=81;', 'missing Core payment_orders.id') for tab in (FULFILLMENTS, NOTIFICATIONS, ACTIONS)],
            ('UPDATE shop_fulfillments SET user_id=999;', 'UPDATE shop_fulfillments SET user_id=7;', 'missing Core users.id'),
        ]:
            with self.subTest(setup=setup):
                self.sql('ext', setup)
                result, stderr = self.cli('--truncate-target', reverse=True, want=1)
                self.assertIn(message, result['error'])
                self.assertNotIn('999', stderr)
                self.assertEqual(result['target_commit'], 'not_attempted')
                self.assertEqual(self.sql('core', 'SELECT name FROM shop_products; SELECT last_value FROM shop_products_id_seq;'), ['preserve', '301'])
                self.assertEqual(self.facts(), before)
                self.sql('ext', undo)
        self.assertTrue(self.cli('--truncate-target', reverse=True)[0]['verified'])
        self.assertEqual(self.facts(), before)

    def test_restrict_and_late_reset_failure_roll_back_business_and_sequence(self):
        self.seed('core')
        self.sql('ext', '''INSERT INTO shop_products(name,fulfillment_mode) VALUES('keep','account_delivery');
           CREATE TABLE fixture_dependency (product_id bigint REFERENCES shop_products(id));''')
        try:
            self.assertIn('SQLSTATE 0A000', self.cli('--truncate-target', want=1)[0]['error'])
        finally:
            self.sql('ext', 'DROP TABLE fixture_dependency;')
        self.sql('ext', 'CREATE TABLE fixture_dependency (order_id bigint REFERENCES ext_shop_payment_mirror(order_id));')
        try:
            self.assertIn('SQLSTATE 0A000', self.cli('--truncate-target', want=1)[0]['error'])
            self.assertEqual(self.sql('ext', "SELECT name FROM shop_products; SELECT nextval('shop_products_id_seq');"), ['keep', '2'])
        finally:
            self.sql('ext', 'DROP TABLE fixture_dependency;')
