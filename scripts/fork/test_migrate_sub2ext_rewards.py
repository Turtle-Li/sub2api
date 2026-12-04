"""Migration tests against authoritative DDL; Docker starts a disposable PG18."""
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import time
import unittest
from unittest.mock import patch
from uuid import uuid4

from scripts.fork import migrate_sub2ext_rewards as m

ROOT = Path(__file__).resolve().parents[2]
EXT = ROOT / 'services/sub2-ext/internal/migrations'
CORE = ROOT / 'backend/migrations'


class MigrationUnitTests(unittest.TestCase):
    def test_uri_and_libpq_dsn_credentials_are_environment_only(self):
        for dsn in ('postgres://u:p%40ss@host:5432/db?sslmode=require',
                    "host=host dbname=db user=u password='p@ss' port=5432 sslmode=require"):
            with self.subTest(dsn_type=dsn.split(':', 1)[0].split('=', 1)[0]):
                env = m.connection_env(dsn)
                self.assertEqual(env['PGPASSWORD'], 'p@ss')
                self.assertEqual(env['PGHOST'], 'host')
                self.assertEqual(env['PGSSLMODE'], 'require')
                with patch.dict(os.environ, SUB2_MIGRATE_PSQL_CONTAINER='test-postgres'):
                    args = m.psql_command(env)
                    self.assertNotIn('p@ss', ' '.join(args))
                    self.assertIn('PGPASSWORD', args)

    def test_invalid_dsn_is_redacted(self):
        for dsn in ('postgres://u:do-not-print@bad:bad/db', 'not-a-dsn do-not-print',
                    'host=db unknown=do-not-print'):
            with self.assertRaisesRegex(m.MigrationError, 'redacted') as err:
                m.connection_env(dsn)
            self.assertNotIn('do-not-print', str(err.exception))

    def test_parser_does_not_echo_unknown_arguments(self):
        result = subprocess.run([sys.executable, str(ROOT / 'scripts/fork/migrate_sub2ext_rewards.py'),
                                 '--direction', 'core-to-ext', '--verify-only', 'do-not-print'],
                                text=True, capture_output=True)
        self.assertEqual(result.returncode, 2)
        self.assertIn('values redacted', result.stderr)
        self.assertNotIn('do-not-print', result.stderr)

    def test_exact_tables_and_sequence_allowlist(self):
        self.assertEqual(len(m.TABLES), 12)
        self.assertEqual(sum(t.ext_status for t in m.TABLES), 2)
        self.assertEqual([t.name for t in m.TABLES if t.serial],
                         ['user_checkin_records', 'reward_activity_logs', 'user_card_drop_events'])
        self.assertNotIn('bonus_credit_ledger', [t.name for t in m.TABLES])
        self.assertLess([t.name for t in m.TABLES].index('reward_card_catalog'),
                        [t.name for t in m.TABLES].index('user_cards'))


@unittest.skipUnless(shutil.which('docker'), 'real PostgreSQL test needs Docker')
class MigrationPostgresTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        if subprocess.run(['docker', 'info'], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode:
            raise unittest.SkipTest('Docker runtime unavailable')
        cls.container = f'sub2-rewards-script-{uuid4().hex[:12]}'
        subprocess.run(['docker', 'run', '-d', '--rm', '--name', cls.container, '-e',
                        'POSTGRES_HOST_AUTH_METHOD=trust', 'postgres:18-alpine'],
                       check=True, stdout=subprocess.DEVNULL)
        cls.addClassCleanup(subprocess.run, ['docker', 'rm', '-f', cls.container],
                            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        for _ in range(40):
            ready = subprocess.run(['docker', 'exec', cls.container, 'pg_isready', '-h',
                                    '127.0.0.1', '-U', 'postgres'], stdout=subprocess.DEVNULL)
            if ready.returncode == 0:
                break
            time.sleep(.25)
        else:
            raise RuntimeError('disposable PostgreSQL was not ready')
        scope = patch.dict(os.environ, SUB2_MIGRATE_PSQL_CONTAINER=cls.container)
        scope.start()
        cls.addClassCleanup(scope.stop)
        cls.dsns = {side: f'postgres://postgres@127.0.0.1/{side}' for side in ('postgres', 'rewards_core', 'rewards_ext')}
        cls.sql('postgres', 'CREATE DATABASE rewards_core; CREATE DATABASE rewards_ext;')
        cls.sql('rewards_core', 'CREATE TABLE users(id bigint PRIMARY KEY); INSERT INTO users VALUES (1); '
                'CREATE TABLE usage_logs(id bigint PRIMARY KEY); '
                'CREATE TABLE membership_catalog_state(singleton bool, revision bigint); '
                'CREATE TABLE membership_tiers(level int, display_name text);')
        for file in (CORE / name for name in ('301_rewards_and_games.sql', '302_card_collection.sql',
                                              '304_rewards_refinements.sql', '305_rewards_economy_rebalance.sql')):
            cls.sql('rewards_core', 'BEGIN;\n'+file.read_text()+'\nCOMMIT;')
        for file in sorted(EXT.glob('00[12]_*.sql')):
            cls.sql('rewards_ext', file.read_text())

    @classmethod
    def sql(cls, side, query):
        with m.Psql(cls.dsns[side], side) as psql:
            return psql.query(query, 'test query')

    def cli(self, reverse=False, *flags, want=0):
        src, dst = ('rewards_ext', 'rewards_core') if reverse else ('rewards_core', 'rewards_ext')
        with tempfile.TemporaryDirectory() as d:
            report = Path(d) / 'report.json'
            env = dict(os.environ, SUB2_MIGRATE_SOURCE_DSN=self.dsns[src], SUB2_MIGRATE_TARGET_DSN=self.dsns[dst])
            done = subprocess.run([sys.executable, str(ROOT / 'scripts/fork/migrate_sub2ext_rewards.py'),
                                   '--direction', 'ext-to-core' if reverse else 'core-to-ext',
                                   '--json-report', str(report), *flags], text=True,
                                  capture_output=True, env=env, timeout=35)
            self.assertEqual(done.returncode, want, done.stderr + done.stdout)
            return json.loads(report.read_text()), done.stderr

    def test_round_trip_and_transactional_failures(self):
        self.sql('rewards_core', "INSERT INTO reward_activity_logs(id,user_id,activity_type,activity_date,payload) "
                 "VALUES (999,1,'fixture',current_date,jsonb_build_object('note',E'line\\nback\\\\slash\\t中文')); "
                 "INSERT INTO user_reward_wallets(user_id, farm_coins) VALUES (1,5); "
                 "INSERT INTO bonus_balance_buckets(user_id,bucket_key,expires_at) VALUES (1,'fixture',now());")
        self.sql('rewards_ext', "UPDATE reward_system_configs SET config_json=config_json||'{\"edited\":true}'::jsonb;")
        self.assertIn('reward_system_configs contains existing non-seed data', self.cli(want=1)[1])
        self.sql('rewards_ext', "UPDATE reward_system_configs SET config_json=config_json-'edited';")
        report, _ = self.cli()  # seeded config and 75-card catalog do not require an override
        self.assertTrue(report['verified'])
        self.assertEqual(len(report['tables']), 12)
        self.assertEqual(report['tables']['user_checkin_records']['target'],
                         {'rows': 0, 'sha256': hashlib.sha256(b'').hexdigest()})
        self.assertEqual(self.sql('rewards_ext', "SELECT status FROM reward_activity_logs WHERE id=999;"), ['committed'])
        self.assertEqual(self.sql('rewards_ext', "SELECT last_value,is_called FROM reward_activity_logs_id_seq;"), ['999|t'])
        self.assertEqual(self.sql('rewards_ext', "SELECT last_value,is_called FROM user_checkin_records_id_seq;"), ['1|f'])
        self.cli(False, '--verify-only')
        self.assertIn('non-seed data', self.cli(want=1)[1])
        self.sql('rewards_ext', 'UPDATE user_reward_wallets SET farm_coins=9;')
        report, error = self.cli(False, '--verify-only', want=1)
        self.assertIn('checksum mismatch: user_reward_wallets', error)
        self.assertEqual(report['target_commit'], 'not_attempted')
        self.assertEqual(self.sql('rewards_ext', 'SELECT farm_coins FROM user_reward_wallets;'), ['9'])
        self.sql('rewards_ext', """
            INSERT INTO ext_outbox_jobs(kind,operation_key,user_id,payload) VALUES('reward_grant','unit-pending',1,'{}');
            INSERT INTO reward_activity_logs(user_id,activity_type,activity_date,status)
            VALUES(1,'aborted',current_date,'compensated'),(1,'uncertain',current_date,'pending');
            INSERT INTO user_checkin_records(user_id,checkin_date,cycle_day,streak_count,membership_level,
                multiplier_bps,base_credit,final_credit,bucket_key,status)
            VALUES(1,current_date,1,1,0,10000,0,0,'fixture','pending');
            """)
        report, error = self.cli(True, '--truncate-target', want=1)
        self.assertIn('pending rewards', error)
        self.assertEqual(report['reward_grant_outbox']['pending'], 1)
        self.assertEqual(report['extension_pending_rows'], {'user_checkin_records': 1, 'reward_activity_logs': 1})
        self.assertEqual(self.sql('rewards_core', 'SELECT farm_coins FROM user_reward_wallets;'), ['5'])
        self.sql('rewards_ext', "UPDATE ext_outbox_jobs SET status='dead_letter';")
        self.assertIn('outbox=0', self.cli(True, '--truncate-target', want=1)[1])
        self.sql('rewards_ext', "UPDATE reward_activity_logs SET status='compensated' WHERE status='pending'; "
                 "UPDATE user_checkin_records SET status='compensated'; INSERT INTO user_reward_wallets(user_id) VALUES(404);")
        # The target user FK rejects an orphan after target TRUNCATE began. Its
        # preexisting rows AND sequence values must survive the failed transaction.
        before = self.sql('rewards_core', 'SELECT last_value,is_called FROM reward_activity_logs_id_seq;')
        self.assertIn('SQLSTATE 23503', self.cli(True, '--truncate-target', want=1)[1])
        self.assertEqual(self.sql('rewards_core', 'SELECT last_value,is_called FROM reward_activity_logs_id_seq;'), before)
        self.assertEqual(self.sql('rewards_core', 'SELECT farm_coins FROM user_reward_wallets;'), ['5'])
        self.sql('rewards_ext', 'DELETE FROM user_reward_wallets WHERE user_id=404;')
        report, error = self.cli(True, '--truncate-target')
        self.assertIn('1 dead_letter', error)
        self.assertEqual(report['target_commit'], 'confirmed')
        self.assertEqual(self.sql('rewards_core', 'SELECT id FROM reward_activity_logs; SELECT count(*) FROM user_checkin_records;'), ['999', '0'])
        self.assertEqual(self.sql('rewards_core', 'SELECT nextval(\'reward_activity_logs_id_seq\');'), ['1000'])
        self.assertEqual(self.sql('rewards_core', 'SELECT count(*) FROM bonus_balance_buckets;'), ['1'])
        self.cli(True, '--verify-only')
