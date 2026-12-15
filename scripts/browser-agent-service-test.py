import plistlib
import runpy
import subprocess
import sys
import unittest
from pathlib import Path
from unittest.mock import patch

script = Path(__file__).with_name('browser-agent-service.py')
module = runpy.run_path(str(script))


class AgentService(unittest.TestCase):
    def test_platforms(self):
        args = ['/a path/agent', '--profile', 'work', '--profile', 'home']
        with patch.object(module['os'], 'getuid', return_value=101, create=True):
            for platform in ['linux', 'darwin', 'win32']:
                with self.subTest(platform=platform):
                    _, data, start, stop = module['service'](platform, args)
                    self.assertIn(b'work', data)
                    self.assertIn(b'home', data)
                    self.assertTrue(start and stop)
                    if platform == 'darwin':
                        self.assertEqual(plistlib.loads(data)['ProgramArguments'], args)

    def test_validate(self):
        for names, status in [(['work', 'home'], 0), (['work', 'work'], 2), (['../work'], 2)]:
            cmd = [sys.executable, str(script), 'preview', '--gateway', 'https://gateway.invalid']
            for name in names:
                cmd.extend(['--profile', name])
            result = subprocess.run(cmd, capture_output=True)
            self.assertEqual(result.returncode, status, result.stderr.decode('utf-8', errors='replace'))


if __name__ == '__main__':
    unittest.main()
