import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { json } from 'node:stream/consumers';
import { setTimeout as wait } from 'node:timers/promises';
import { chromium, expect } from '@playwright/test';

const [origin, pid, scenario] = process.argv.slice(2);
assert.match(origin, /^http:\/\/127\.0\.0\.1:\d+$/u);
assert.match(pid, /^\d+$/u);
const { owner, peer, fileTarget } = await json(process.stdin);
assert.equal(peer.host, '127.0.0.1');
const browser = await chromium.launch();
const result = { chromium: browser.version() };

const plugin = (name) => '/api/plugins/' + encodeURIComponent('@nexus-terminal/' + name);

const files = plugin('file-manager');

const elapsed = (start) => Math.round(performance.now() - start);

async function rssKiB() {
	const text = await readFile('/proc/' + pid + '/smaps_rollup', 'utf8');
	const match = /^Rss:\s+(\d+) kB$/mu.exec(text);
	assert.ok(match);
	return Number(match[1]);
}

// Mutate the installation only after measuring the terminal-only configuration.
async function exerciseFileChanges(page, session, panel, listing, echo) {
	const manager = plugin('marketplace') + '/manager';
	const record = manager + '/plugins/' + encodeURIComponent(fileTarget.pluginId);

	async function read(path) {
		const response = await page.request.get(path);
		assert.equal(response.status(), 200, path);
		return response.json();
	}

	async function change(method, path, data) {
		const response = await page.request.fetch(path, { method, data });
		assert.equal(response.status(), 202, path);
		const { id } = await response.json();
		await expect
			.poll(
				async () => {
					const op = await read(manager + '/operations/' + id);
					assert.notEqual(op.state, 'failed', op.error);
					return op.state === 'succeeded' && op.committed;
				},
				{ timeout: 15000 },
			)
			.toBe(true);
	}

	async function attachment() {
		const { items } = await read(plugin('workspace') + '/sessions');
		assert.equal(items.length, 1);
		assert.equal(items[0].id, session.id);
		assert.equal(items[0].terminal, 'running');
		assert.ok(items[0].attachmentId);
		return items[0].attachmentId;
	}

	async function fileSessionID() {
		const { items } = await read(files + '/sessions');
		assert.equal(items.length, 1);
		assert.ok(items[0].id);
		return items[0].id;
	}

	const original = await attachment();
	await expect(panel).toHaveCount(0);
	const preview = await page.request.post(manager + '/install-plan', { data: fileTarget });
	assert.equal(preview.status(), 200);
	const { target, revision, blockers, steps } = await preview.json();
	assert.deepEqual(blockers, []);
	assert.deepEqual(
		steps.filter((step) => step.action !== 'reuse').map((step) => step.package.name),
		[fileTarget.pluginId],
	);
	await change('POST', manager + '/install', { target, revision });
	await panel.waitFor();
	await echo('A');
	await panel.tap();
	await listing.waitFor();
	const first = await fileSessionID();

	// Revoke while the real SFTP panel is visible. The terminal must not reconnect.
	const impact = await read(record + '/runtime-impact');
	assert.deepEqual(impact.dependents, []);
	await change('PATCH', record, { enabled: false, impactRevision: impact.revision });
	await expect(panel).toHaveCount(0);
	await listing.waitFor({ state: 'hidden' });
	await echo('B');
	assert.equal(await attachment(), original);

	await change('PATCH', record, { enabled: true });
	await panel.waitFor();
	assert.deepEqual((await read(files + '/sessions')).items, []);
	await echo('C');
	await panel.tap();
	await listing.waitFor();
	assert.notEqual(await fileSessionID(), first);
	assert.equal(await attachment(), original);
}

try {
	const page = await browser.newPage({
		baseURL: origin,
		locale: 'en-US',
		viewport: { width: 390, height: 844 },
		hasTouch: true,
		isMobile: true,
	});
	page.setDefaultTimeout(10000);
	const failures = [];
	let remoteOutput = '';
	page.on('websocket', (socket) => {
		if (new URL(socket.url()).pathname !== plugin('workspace') + '/terminal') return;
		socket.on('framereceived', ({ payload }) => {
			if (Buffer.isBuffer(payload)) remoteOutput += payload.toString();
		});
	});
	page.on('pageerror', (err) => failures.push(err.message));

	const button = (name) =>
		page.getByRole('button', { name, exact: true }).and(page.locator(':not([aria-busy="true"])')).first();

	const request = async (path, data) => {
		const response = await page.request.post(path, { data });
		assert.ok(response.ok(), path + ' ' + response.status());
		return response;
	};

	await request('/api/auth/login', owner);
	if (scenario !== 'empty') {
		const credential = await (
			await request(plugin('credentials') + '/credentials', {
				credential: { type: 'password', name: 'Fixture', username: peer.username, password: peer.password },
			})
		).json();
		await request(plugin('connections') + '/connections', {
			connection: {
				type: 'ssh',
				name: 'Loopback',
				host: peer.host,
				port: peer.port,
				credentialId: credential.id,
			},
		});
	}
	// Model one read-ahead in the harness. The host opens the real pinned file
	// session. The panel can consume each response only once for the exact target.
	let prefetched, target, directoryURL;
	let filesOpened = 0,
		listings = 0;
	await page.route('**/*', async (route) => {
		const req = route.request();
		const url = new URL(req.url());
		if (url.origin !== origin) return route.abort();
		if (url.pathname === files + '/terminal-sessions' && req.method() === 'POST') {
			filesOpened++;
			assert.deepEqual(req.postDataJSON(), target);
			if (prefetched && filesOpened === 1) {
				return route.fulfill({ response: (await prefetched).session });
			}
		}
		if (url.pathname.startsWith(files + '/sessions/') && url.pathname.endsWith('/directory')) {
			listings++;
			if (prefetched && listings === 1) {
				const { directory } = await prefetched;
				assert.equal(url.pathname + url.search, directoryURL);
				return route.fulfill({ response: directory });
			}
		}
		return route.continue();
	});
	await wait(4000);
	result.idleRSSKiB = await rssKiB();
	const nav = performance.now();
	await page.goto('/', { waitUntil: 'commit' });
	await button('Settings').waitFor();
	result.desktopMS = elapsed(nav);
	const launcher = button(scenario === 'empty' ? 'Settings' : 'Remote Terminal');
	await launcher.waitFor();
	result.launcherMS = elapsed(nav);
	const open = performance.now();
	await launcher.tap();
	if (scenario === 'empty') {
		await page.getByRole('button', { name: 'Dark', exact: true }).waitFor();
		result.openMS = elapsed(open);
		result.activeRSSKiB = await rssKiB();
	} else {
		const local = page.getByText('Loopback', { exact: true }).first();
		await local.waitFor();
		result.openMS = elapsed(open);
		await local.tap();
		await page.getByLabel(peer.fingerprint, { exact: true }).waitFor();
		const created = page.waitForResponse(
			(r) => new URL(r.url()).pathname === plugin('workspace') + '/sessions' && r.request().method() === 'POST',
		);
		const connected = performance.now();
		await button('Trust and connect').tap();
		const {
			result: { session },
		} = await (await created).json();
		assert.ok(session.id);
		assert.equal(session.endpoint.fingerprint, peer.fingerprint);
		target = { connectionId: session.connectionId, endpoint: session.endpoint };
		if (scenario === 'terminal-files-prefetch') {
			const started = performance.now();
			prefetched = (async () => {
				const session = await request(files + '/terminal-sessions', target);
				const { result: opened } = await session.json();
				assert.equal(opened.state, 'opened');
				directoryURL = files + '/sessions/' + opened.session.id + '/directory?path=.&offset=0';
				const directory = await page.request.get(directoryURL);
				assert.equal(directory.status(), 200);
				result.prefetchMS = elapsed(started);
				return { session, directory };
			})();
		}
		const output = page.locator('.xterm-rows:visible');
		await output.filter({ hasText: 'fixture$' }).waitFor();
		result.connectMS = elapsed(connected);
		await page.locator('.xterm-screen:visible').tap();
		const input = performance.now();
		await page.keyboard.type('Q');
		await output.filter({ hasText: 'fixture$ Q' }).waitFor();
		result.echoMS = elapsed(input);
		result.connectedToEchoMS = elapsed(connected);
		assert.equal(filesOpened, 0);
		assert.equal(listings, 0);
		const panel = button('Files');
		const listing = page
			.getByRole('dialog', { name: 'Files', exact: true })
			.getByText('readme.txt', { exact: true });
		if (scenario !== 'terminal') {
			await panel.waitFor();
			const opening = performance.now();
			await panel.tap();
			await listing.waitFor();
			result.filesMS = elapsed(opening);
			assert.equal(filesOpened, 1);
			assert.equal(listings, 1);
		}
		result.activeRSSKiB = await rssKiB();
		await expect.poll(() => remoteOutput.endsWith('Q')).toBe(true);
		if (scenario === 'terminal') {
			let typed = 'Q';
			await exerciseFileChanges(page, session, panel, listing, async (key) => {
				await page.locator('.xterm-screen:visible').tap();
				await page.keyboard.type(key);
				typed += key;
				await output.filter({ hasText: 'fixture$ ' + typed }).waitFor();
				await expect.poll(() => remoteOutput.endsWith(typed)).toBe(true);
			});
			assert.equal(filesOpened, 2);
			assert.equal(listings, 2);
			result.liveFileChanges = true;
		}
	}
	assert.deepEqual(failures, []);
	console.log(JSON.stringify(result));
} finally {
	await browser.close();
}
