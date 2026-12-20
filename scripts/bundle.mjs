import { copyFile, mkdir, readFile, readdir, rm, writeFile } from 'node:fs/promises';
import { dirname, join } from 'node:path';
import { gzipSync } from 'node:zlib';

// Embed one representation per asset. The host can stream the decoded bytes to identity clients.
const input = 'dist/frontend';
const output = 'backend/dist/bundle';
await rm(output, { recursive: true, force: true });
for (const file of await readdir(input, { recursive: true, withFileTypes: true })) {
	if (!file.isFile()) continue;
	const source = join(file.parentPath, file.name);
	const target = join(output, source.slice(input.length));
	await mkdir(dirname(target), { recursive: true });
	if (/\.(js|css|html|svg|json|wasm)$/u.test(file.name)) {
		await writeFile(target + '.gz', gzipSync(await readFile(source), { level: 9 }));
	} else {
		await copyFile(source, target);
	}
}
