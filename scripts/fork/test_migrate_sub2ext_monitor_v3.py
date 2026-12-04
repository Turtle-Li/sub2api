"""Exercise the exact monitor copy contract against disposable PostgreSQL 18."""
import json
import os
import subprocess
import sys
import tempfile
import time
import unittest
from pathlib import Path
from unittest.mock import patch
from uuid import uuid4

from scripts.fork import migrate_sub2ext_monitor_v3 as m

ROOT = Path(__file__).resolve().parents[2]
CLI = ROOT / 'scripts/fork/migrate_sub2ext_monitor_v3.py'
CONFIG, CATEGORIES, COMPONENTS = (t.name for t in m.TABLES)


class MigrationUnitTests(unittest.TestCase):
    def test_exact_data_allowlist_and_serial_ids(self):
        self.assertEqual([t.name for t in m.TABLES], [
            'channel_monitor_v3_config', 'channel_monitor_v3_categories', 'channel_monitor_v3_components'])
        self.assertEqual([t.name for t in m.TABLES if t.serial], [CATEGORIES, COMPONENTS])
        self.assertIn('group_probe', m.COLUMNS[CONFIG])

    def test_command_line_and_connection_values_are_redacted(self):
        for args in (['--direction', 'do-not-print'], ['--direction', 'core-to-ext', '--bad=do-not-print']):
            done = subprocess.run([sys.executable, str(CLI), *args], capture_output=True, text=True)
            self.assertEqual(done.returncode, 2)
            self.assertNotIn('do-not-print', done.stderr)
        with self.assertRaisesRegex(m.common.MigrationError, 'redacted') as captured:
            m.common.connection_env('postgres://user:do-not-print@127.0.0.1:not-a-port/db')
        self.assertNotIn('do-not-print', str(captured.exception))


class MigrationPostgresTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.container = 'sub2-monitor-script-' + uuid4().hex[:12]
        subprocess.run(['docker', 'run', '-d', '--rm', '--name', cls.container,
                        '-e', 'POSTGRES_HOST_AUTH_METHOD=trust', 'postgres:18-alpine'],
                       check=True, stdout=subprocess.DEVNULL)
        cls.addClassCleanup(subprocess.run, ['docker', 'rm', '-f', cls.container],
                            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        for _ in range(80):
            if not subprocess.run(['docker', 'exec', cls.container, 'pg_isready', '-h', '127.0.0.1', '-U', 'postgres'],
                                  stdout=subprocess.DEVNULL).returncode:
                break
            time.sleep(.25)
        else:
            raise RuntimeError('disposable PostgreSQL 18 was not ready')
        fixture = patch.dict(os.environ, SUB2_MIGRATE_PSQL_CONTAINER=cls.container)
        fixture.start()
        cls.addClassCleanup(fixture.stop)
        cls.dsns = {db: f'postgres://postgres@127.0.0.1/{db}' for db in ('postgres', 'monitor_core', 'monitor_ext')}
        cls.sql('postgres', 'CREATE DATABASE monitor_core; CREATE DATABASE monitor_ext;')
        cls.sql('monitor_core', 'CREATE TABLE groups(id bigint primary key); INSERT INTO groups VALUES (11);')
        for name in ('267_channel_monitor_v3.sql', '268_channel_monitor_group_probes.sql'):
            cls.sql('monitor_core', (ROOT / 'backend/migrations' / name).read_text())
        cls.sql('monitor_ext', (ROOT / 'services/sub2-ext/internal/migrations/003_channel_monitor_v3.sql').read_text())

    @classmethod
    def sql(cls, db, query):
        with m.common.Psql(cls.dsns[db], db) as psql:
            return psql.query(query, 'fixture SQL')

    def setUp(self):
        for db in ('monitor_core', 'monitor_ext'):
            self.sql(db, f'TRUNCATE {CONFIG},{CATEGORIES},{COMPONENTS} RESTART IDENTITY RESTRICT; INSERT INTO {CONFIG}(id) VALUES(1);')

    def cli(self, *flags, reverse=False, want=0, target=None):
        src, dst = ('monitor_ext', 'monitor_core') if reverse else ('monitor_core', 'monitor_ext')
        with tempfile.TemporaryDirectory() as folder:
            report = Path(folder) / 'report.json'
            done = subprocess.run([sys.executable, str(CLI), '--direction', 'ext-to-core' if reverse else 'core-to-ext',
                                   '--json-report', str(report), *flags], text=True, capture_output=True, timeout=35,
                                  env=dict(os.environ, SUB2_MIGRATE_SOURCE_DSN=self.dsns[src], SUB2_MIGRATE_TARGET_DSN=target or self.dsns[dst]))
            self.assertEqual(done.returncode, want, done.stderr + done.stdout)
            return json.loads(report.read_text()), done.stderr

    def test_round_trip_featured_component_checksums_sequences_and_unowned_rows(self):
        self.sql('monitor_core', f"""INSERT INTO {CATEGORIES}(id,name,description,created_at) VALUES(81,'海',E'line\\n\\tback\\\\slash','2026-01-02 10:30:21-08');
            INSERT INTO {COMPONENTS}(id,category_id,name,group_id) VALUES(92,81,'monitor',11);
            UPDATE {CONFIG} SET featured_component_id=92,public_enabled=true,version=24;
            INSERT INTO channel_monitor_v3_group_probes (id,group_id,model,slot_start,outcome,account_id)
            VALUES (92,11,'synthetic',now(),'success',9001);""")
        self.sql('monitor_ext', 'UPDATE ext_monitor_v3_sync_state SET probe_after_id=567 WHERE id=1;')
        copied, _ = self.cli()
        self.assertTrue(copied['verified'])
        self.assertEqual(copied['target_commit'], 'confirmed')
        for table in copied['tables'].values():
            self.assertEqual(table['source'], table['target'])
            self.assertEqual(table['source'], table['target_before_commit'])
        self.assertEqual(self.sql('monitor_ext', f'SELECT featured_component_id FROM {CONFIG};'), ['92'])
        self.assertEqual(self.sql('monitor_ext', f"INSERT INTO {CATEGORIES}(name) VALUES('extension-only') RETURNING id;"), ['82'])
        self.assertEqual(self.sql('monitor_ext', f"INSERT INTO {COMPONENTS}(name,group_id) VALUES('extension-only',11) RETURNING id;"), ['93'])
        rolled_back, _ = self.cli('--truncate-target', reverse=True)
        self.assertTrue(rolled_back['verified'])
        self.assertTrue(self.cli('--verify-only', reverse=True)[0]['verified'])
        self.assertEqual(self.sql('monitor_core', 'SELECT account_id FROM channel_monitor_v3_group_probes WHERE id=92;'), ['9001'])
        self.assertEqual(self.sql('monitor_ext', 'SELECT probe_after_id FROM ext_monitor_v3_sync_state;'), ['567'])
        self.assertEqual(self.sql('monitor_core', f"INSERT INTO {CATEGORIES}(name) VALUES('post-rollback') RETURNING id;"), ['83'])
        self.assertEqual(self.sql('monitor_core', f"INSERT INTO {COMPONENTS}(name,group_id) VALUES('post-rollback',11) RETURNING id;"), ['94'])

    def test_nonseed_and_wrong_direction_refuse_to_truncate(self):
        self.sql('monitor_ext', f"UPDATE {CONFIG} SET footer_note='changed' WHERE id=1;")
        refused, _ = self.cli(want=1)
        self.assertIn('non-seed', refused['error'])
        self.assertEqual(self.sql('monitor_ext', f'SELECT footer_note FROM {CONFIG};'), ['changed'])
        dsns = dict(self.dsns, monitor_core=self.dsns['monitor_ext'], monitor_ext=self.dsns['monitor_core'])
        with patch.object(self, 'dsns', dsns):
            self.assertIn('wrong side', self.cli('--truncate-target', want=1)[0]['error'])

    def test_aliased_database_and_concurrent_writer_fail_nowait(self):
        src = self.dsns['monitor_core']
        result, stderr = self.cli('--truncate-target', want=1, target=src + '?application_name=do-not-print')
        self.assertIn('SQLSTATE 55P03', result['error'])
        self.assertNotIn('do-not-print', stderr)
        with m.common.Psql(src, 'locked fixture') as lock:
            lock.command(f'BEGIN; LOCK {CONFIG} IN ROW EXCLUSIVE MODE;', 'hold simulated writer')
            result, _ = self.cli('--truncate-target', want=1)
            self.assertIn('SQLSTATE 55P03', result['error'])

    def test_mid_copy_fk_failure_rolls_back_prior_truncate_and_sequences(self):
        self.sql('monitor_core', f"INSERT INTO {CATEGORIES}(name) VALUES('keep');")
        self.sql('monitor_ext', f"INSERT INTO {CATEGORIES}(id,name) VALUES(41,'replace'); INSERT INTO {COMPONENTS}(id,group_id,name) VALUES(42,999,'invalid');")
        result, stderr = self.cli('--truncate-target', reverse=True, want=1)
        self.assertIn('SQLSTATE 23503', result['error'])
        self.assertNotIn('999', stderr)
        self.assertEqual(result['target_commit'], 'not_attempted')
        self.assertEqual(self.sql('monitor_core', f'SELECT name FROM {CATEGORIES};'), ['keep'])
        self.assertEqual(self.sql('monitor_core', f"INSERT INTO {CATEGORIES}(name) VALUES('next') RETURNING id;"), ['2'])

    def test_type_drift_and_external_truncate_dependency_fail_closed(self):
        self.sql('monitor_ext', f'ALTER TABLE {CATEGORIES} ADD COLUMN hidden text;')
        try:
            self.assertIn('columns or types', self.cli('--truncate-target', want=1)[0]['error'])
        finally:
            self.sql('monitor_ext', f'ALTER TABLE {CATEGORIES} DROP COLUMN hidden;')
        self.sql('monitor_ext', f'CREATE TABLE ext_monitor_fixture_ref(category_id bigint REFERENCES {CATEGORIES});')
        try:
            self.assertIn('SQLSTATE 0A000', self.cli('--truncate-target', want=1)[0]['error'])
        finally:
            self.sql('monitor_ext', 'DROP TABLE ext_monitor_fixture_ref;')
