"""Manage a per-user graphical login Agent. Never supply pairing codes to this installer."""
import argparse
import os
from pathlib import Path
import plistlib
import re
import subprocess
import sys
import time
from urllib.parse import urlsplit

NAME = 'sub2api-browser-agent'
ROOT = Path.home() / '.sub2api-agent'
STOP = ROOT / 'stop'


def service(platform, args):
    if platform == 'darwin':
        target = Path.home() / 'Library/LaunchAgents' / (NAME + '.plist')
        domain = 'gui/' + str(os.getuid())
        data = plistlib.dumps(dict(Label=NAME, ProgramArguments=args, RunAtLoad=True,
                                    KeepAlive=dict(SuccessfulExit=False), ThrottleInterval=30,
                                    StandardErrorPath=str(ROOT / 'agent.log')))
        return target, data, [['launchctl', 'bootstrap', domain, str(target)]], [
            ['launchctl', 'bootout', domain, str(target)]]
    if platform == 'win32':
        target = ROOT / 'task.ps1'
        def quote(value):
            return "'" + value.replace("'", "''") + "'"
        text = f"""$ErrorActionPreference = 'Stop'
$user = [System.Security.Principal.WindowsIdentity]::GetCurrent().Name
$action = New-ScheduledTaskAction -Execute {quote(args[0])} -Argument {quote(subprocess.list2cmdline(args[1:]))}
$trigger = New-ScheduledTaskTrigger -AtLogOn -User $user
$principal = New-ScheduledTaskPrincipal -UserId $user -LogonType Interactive
$settings = New-ScheduledTaskSettingsSet -ExecutionTimeLimit ([TimeSpan]::Zero) -RestartCount 3 -RestartInterval (New-TimeSpan -Minutes 1)
Register-ScheduledTask -TaskName '{NAME}' -Action $action -Trigger $trigger -Settings $settings -Principal $principal -Force
Start-ScheduledTask -TaskName '{NAME}'
"""
        return target, text.encode('utf-8-sig'), [['powershell.exe', '-NoProfile', '-File', str(target)]], [
            ['schtasks.exe', '/Delete', '/TN', NAME, '/F']]
    if platform != 'linux':
        raise ValueError('Unsupported system')
    target = Path.home() / '.config/systemd/user' / (NAME + '.service')
    def escape(value):
        if any(c in value for c in '\n\r'):
            raise ValueError('Invalid argument')
        return '"' + value.replace('\\', '\\\\').replace('"', '\\"').replace('%', '%%').replace('$', '$$') + '"'
    data = ('[Unit]\nDescription=Sub2API Browser Agent\nPartOf=graphical-session.target\n'
            '[Service]\nExecStart=' + ' '.join(map(escape, args)) +
            '\nRestart=on-failure\nRestartSec=30\nTimeoutStopSec=45\n'
            '[Install]\nWantedBy=graphical-session.target\n')
    ctl = ['systemctl', '--user']
    return target, data.encode(), [ctl + ['daemon-reload'], ctl + ['enable', '--now', target.name]], [
        ctl + ['disable', '--now', target.name]]


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('action', choices=['install', 'remove', 'upgrade', 'preview'])
    parser.add_argument('--binary', default='chatgpt-browser-agent')
    parser.add_argument('--gateway', default='')
    parser.add_argument('--profile', action='append', default=[])
    parser.add_argument('--browser', choices=['chrome', 'chromium', 'edge'], default='chromium')
    opts = parser.parse_args()
    binary = Path(opts.binary).resolve()
    if opts.action != 'remove':
        url = urlsplit(opts.gateway)
        if url.scheme != 'https' or not url.hostname or url.username is not None or url.query or url.fragment:
            parser.error('Require an HTTPS origin without credentials')
        if not 1 <= len(opts.profile) <= 8 or len(set(opts.profile)) != len(opts.profile) or any(
                not re.fullmatch('[a-z0-9][a-z0-9_-]{0,31}', p) for p in opts.profile):
            parser.error('Choose one to eight distinct profiles')
        if opts.action != 'preview':
            subprocess.run([str(binary), '--version'], check=True, timeout=10)
    args = [str(binary), '--gateway-url', opts.gateway, '--browser', opts.browser, '--stop-file', str(STOP), '--control-dir', str(ROOT)]
    for p in opts.profile:
        args.extend(['--profile', p])
    path, data, start, end = service(sys.platform, args)
    if opts.action == 'preview':
        # UTF-8 output must not depend on the Windows pipe code page.
        sys.stdout.buffer.write(data)
        if not data.endswith(b'\n'):
            sys.stdout.buffer.write(b'\n')
        return
    ROOT.mkdir(mode=0o700, exist_ok=True)
    if opts.action in ('remove', 'upgrade'):
        STOP.touch(mode=0o600)
        if sys.platform == 'win32':
            time.sleep(4)
        for command in end:
            subprocess.run(command, check=True)
        path.unlink(missing_ok=True)
        if opts.action == 'remove':
            return
    elif path.exists():
        parser.error('Service exists, use upgrade')
    STOP.unlink(missing_ok=True)
    path.parent.mkdir(parents=True, exist_ok=True)
    with path.open('xb') as f:
        f.write(data)
    for command in start:
        subprocess.run(command, check=True)


if __name__ == '__main__':
    main()
