"""Compile checked-in installer translations. No runtime dependencies or network.
Run python scripts/installer-locales.py [--check] after editing installer-locales.tsv.
"""
from pathlib import Path
import json
import sys

ROOT = Path(__file__).resolve().parents[1]
LANGS = 'en zh zh-TW ja ko de es fr pl pt-BR ru vi ar'.split()
lines = (ROOT / 'scripts/installer-locales.tsv').read_text(encoding='utf-8').splitlines()
if lines[0].split('\t') != ['key', *LANGS]:
    raise SystemExit('Unexpected locale set')
data = {}
for line in lines[1:]:
    key, *cells = line.split('\t')
    if key in data or not key.isalnum() or not key.isascii() or len(cells) != len(LANGS) or not all(x.strip() for x in cells):
        raise SystemExit('Invalid translation row: ' + key)
    data[key] = cells


def embed(relative, payload):
    path = ROOT / relative
    text = path.read_text(encoding='utf-8')
    start, end = '# BEGIN generated installer messages', '# END generated installer messages'
    before, rest = text.split(start)
    _, after = rest.split(end)
    changed = before + start + '\n' + payload + '\n' + end + after
    if text != changed:
        if '--check' in sys.argv:
            raise SystemExit('Regenerate ' + relative)
        path.write_text(changed, encoding='utf-8', newline='\n')


def powershell(path, keys):
    # ASCII JSON escapes survive Windows PowerShell 5.1 file and HTTP decoding.
    rows = [json.dumps(k) + ':' + json.dumps(data[k], ensure_ascii=True).replace("'", r'\u0027') for k in keys]
    embed(path, "$catalog = @'\n{\n" + ',\n'.join(rows) + "\n}\n'@ | ConvertFrom-Json")


def shell(path, keys):
    # Only fixed catalog data is decoded. Values from the environment never
    # become a format string or shell source. POSIX printf %b accepts \\0ooo.
    def quote(s):
        return ''.join(chr(b) if 32 <= b < 127 and b not in (39, 92, 124) else '\\0%03o' % b for b in s.encode())
    embed(path, '\n'.join("        " + k + ") row='" + '|'.join(map(quote, data[k])) + "' ;;" for k in keys))


powershell('scripts/windows/Install-UI.ps1', data)
powershell('install.ps1', 'install bridge lookup release verifiedSource download launch admin invalid checksum fetchFailed notStarted unsupported retry'.split())
shell('install.sh', 'unsupported userOnly invalid fetchFailed checksum failed'.split())
path = ROOT / 'internal/linuxinstall/messages.json'
payload = '{' + ',\n'.join(json.dumps(k) + ': ' + json.dumps(v, ensure_ascii=False, separators=(',', ': ')) for k, v in data.items()) + '}\n'
if '--check' in sys.argv:
    if path.read_text(encoding='utf-8') != payload:
        raise SystemExit('Regenerate ' + path.name)
else:
    path.write_text(payload, encoding='utf-8', newline='\n')
print('Validated', len(data), 'messages in', len(LANGS), 'languages')
