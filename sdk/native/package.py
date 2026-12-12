"""Build a deterministic Linux backend tgz and a single-package test catalog."""

import base64
import gzip
import hashlib
import io
import json
import pathlib
import re
import sys
import tarfile
import urllib.parse

if len(sys.argv) != 7:
    sys.exit('Usage: package.py <url> <output directory> <package.json> <library> <arch> <version>')
base, output, manifest_path, binary_path, arch, version = sys.argv[1:]
if arch not in {'amd64', 'arm64'}:
    sys.exit('Unsupported architecture')
url = urllib.parse.urlsplit(base)
if url.scheme not in {'http', 'https'} or not url.hostname or url.username is not None or url.query or url.fragment:
    sys.exit('Invalid repository base URL')
out = pathlib.Path(output)
out.mkdir(parents=True, exist_ok=True)
library = pathlib.Path(binary_path)
manifest = pathlib.Path(manifest_path).read_bytes()
pkg = json.loads(manifest)
name = pkg['name'].split('/')[-1]
if not re.fullmatch(r'[a-z0-9_-][a-z0-9._-]*', name):
    sys.exit('Invalid plugin name')
if pkg['version'] != version or not re.fullmatch(r'[0-9][0-9A-Za-z.+-]*', version):
    sys.exit('Mismatched or invalid plugin version')
if pkg['nexus']['entry'] != {'backend': 'native/backend.so'}:
    sys.exit('Expected a backend-only native package')
archive = out / f'{name}-{version}-linux-{arch}.tgz'
with archive.open('wb') as file, gzip.GzipFile(filename='', fileobj=file, mode='wb', mtime=0) as stream:
    with tarfile.open(mode='w|', fileobj=stream, format=tarfile.USTAR_FORMAT) as tar:
        for path, data in [('package.json', manifest), (pkg['nexus']['entry']['backend'], library.read_bytes())]:
            item = tarfile.TarInfo('package/' + path)
            item.size = len(data)
            tar.addfile(item, io.BytesIO(data))
digest = base64.b64encode(hashlib.sha256(archive.read_bytes()).digest()).decode()
distribution = {
    'tarball': base.rstrip('/') + '/' + archive.name,
    'integrity': 'sha256-' + digest,
    'platform': {'os': 'linux', 'arch': arch, 'libc': 'glibc', 'abi': '1'},
}
catalog = [{'id': pkg['name'], 'versions': [{'package': pkg, 'distributions': [distribution]}]}]
(out / 'catalog.json').write_text(json.dumps(catalog, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')
print(archive)
