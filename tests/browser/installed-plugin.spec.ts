import { settingsBase, settingsLayoutPath, backupBase, SettingsTopic } from '../fixtures/builtin-api.js';
import { version as hostVersion } from '../../package.json' with { type: 'json' };
import { once } from 'node:events';
import { createHash } from 'node:crypto';
import { create as createArchive } from 'tar';
import { createServer } from 'node:http';
import { mkdir, mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join, win32 } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import { isIP, type AddressInfo } from 'node:net';
import type { APIRequestContext, CDPSession } from '@playwright/test';
import { browserFrontendDirectory, copyTestPluginFrontend } from './frontend-fixture.js';
import { browserTest as test, expect } from './plugin-host-fixture.js';
import { preview } from 'vite';
import { GoHost } from '../fixtures/go-host.js';
import { MarketplaceInstallPlanSchema } from '../../frontend/app/marketplace/marketplace-install-types.js';
import { MarketplaceRepositorySchema } from '../../frontend/app/marketplace/marketplace-catalog-types.js';
import { BackupFileSchema } from '../../frontend/app/backup/backup-http-types.js';
import {
	InstalledPluginListSchema,
	MarketplaceRuntimeImpactSchema,
} from '../../frontend/app/marketplace/marketplace-http-types.js';
import { PluginFrontendsTopic } from '../../frontend/plugin/registry/registry-types.js';
import { MarketplacePluginId } from '../../frontend/app/marketplace/marketplace-types.js';
import { MarketplaceOperationSchema } from '../../frontend/app/marketplace/marketplace-types.js';
import { SettingsSnapshotSchema } from '../../frontend/app/settings/settings-http-types.js';
import { DesktopLayoutSnapshotSchema } from '../../frontend/system/layout/desktop-layout-types.js';

import { StateCommandSchema, StateMessageSchema, stateTopicKey } from '../../frontend/system/state/state-ws-types.js';
import type { DesktopProfile } from '../../frontend/desktop/home/desktop-api.js';
import { backendProxy } from '../../vite.config.js';

const pluginId = '@nexus-terminal/test';
const marketplace = `/api/plugins/${encodeURIComponent(MarketplacePluginId)}/manager`;

async function buildPlugin(directory: string, version: string): Promise<void> {
	const output = join(directory, 'dist/browser');
	await mkdir(output, { recursive: true });
	await writeFile(
		join(directory, 'package.json'),
		JSON.stringify({
			name: pluginId,
			version,
			type: 'module',
			peerDependencies: { 'nexus-terminal': '^' + hostVersion },
			nexus: { kind: 'extension', entry: { frontend: 'dist/browser/index.mjs' } },
		}),
	);
	await copyTestPluginFrontend(output);
	await writeFile(
		join(output, 'index.mjs'),
		`
		import { PluginLogInputSchema } from 'nexus-terminal/browser';
		import { activate as activateView } from './bundle.js';
		export { deactivate } from './bundle.js';
		export function activate(context) {
			context.app.log.report(PluginLogInputSchema.parse({ level: 'info', code: 'TEST_INSTALLED_FRONTEND' }));
			context.contribute({
				themes: [{ id: 'fixture', label: 'Fixture theme', mode: 'dark', tokens: { '--ui-primary': '#123456' } }],
			});
			return activateView(context);
		}
	`,
	);
	await mkdir(join(output, 'styles'));
	await writeFile(join(output, 'styles/demo.css'), ':root { --fixture-color: red; }');
	await writeFile(join(directory, 'private.js'), '// outside the browser artifact directory');
}

/** 仅通过市场 HTTP 契约装入测试包，浏览器测试不访问宿主数据库。 */
class TestRepository {
	readonly #packages = new Map<string, Buffer>();
	readonly #server = createServer((request, response) => {
		const resource = this.#packages.get(request.url ?? '');
		if (resource) response.end(resource);
		else response.writeHead(404).end();
	});
	#url = '';
	#id?: string;

	async open(
		directory: string,
		plugins = [{ id: pluginId, versions: ['1.0.0', '2.0.0'], build: buildPlugin }],
	): Promise<void> {
		this.#server.listen(0, '127.0.0.1');
		await once(this.#server, 'listening');
		this.#url = 'http://127.0.0.1:' + (this.#server.address() as AddressInfo).port;
		const catalog = [];
		for (const plugin of plugins) {
			const versions = [];
			for (const version of plugin.versions) {
				const root = join(directory, plugin.id, version);
				await plugin.build(root, version);
				const file = join(root, 'plugin.tgz');
				await createArchive({ cwd: root, file, gzip: true, prefix: 'package/' }, ['package.json', 'dist']);
				const archive = await readFile(file);
				const path = '/' + encodeURIComponent(plugin.id) + '-' + version + '.tgz';
				this.#packages.set(path, archive);
				versions.push({
					package: JSON.parse(await readFile(join(root, 'package.json'), 'utf8')),
					distributions: [
						{
							tarball: this.#url + path,
							integrity: 'sha512-' + createHash('sha512').update(archive).digest('base64'),
						},
					],
				});
			}
			catalog.push({ id: plugin.id, versions });
		}
		this.#packages.set('/catalog.json', Buffer.from(JSON.stringify(catalog)));
	}

	async register(request: APIRequestContext, origin: string): Promise<void> {
		if (!this.#id) {
			const source = await request.post(
				origin + '/api/plugins/' + encodeURIComponent(MarketplacePluginId) + '/repositories',
				{
					data: { url: this.#url + '/catalog.json' },
				},
			);
			this.#id = MarketplaceRepositorySchema.parse(await source.json()).id;
		}
	}

	async install(request: APIRequestContext, origin: string, version: string): Promise<void> {
		await this.register(request, origin);
		const response = await request.post(origin + marketplace + '/install-plan', {
			data: { kind: 'repository', repositoryId: this.#id, pluginId, version },
		});
		const plan = MarketplaceInstallPlanSchema.parse(await response.json());
		expect(plan.blockers).toEqual([]);
		const accepted = await request.post(origin + marketplace + '/install', {
			data: { target: plan.target, revision: plan.revision },
		});
		expect(accepted.status()).toBe(202);
		const { id } = MarketplaceOperationSchema.parse(await accepted.json());
		await expect
			.poll(async () => {
				const operation = await request.get(origin + marketplace + '/operations/' + id);
				return MarketplaceOperationSchema.parse(await operation.json()).state;
			})
			.toBe('succeeded');
	}

	async close(): Promise<void> {
		this.#server.closeAllConnections();
		if (this.#server.listening) await new Promise<void>((resolve) => this.#server.close(() => resolve()));
	}
}

async function previewRuntimeImpact(request: APIRequestContext, origin: string) {
	const response = await request.get(
		`${origin}${marketplace}/plugins/${encodeURIComponent(pluginId)}/runtime-impact`,
	);
	expect(response.status()).toBe(200);
	return MarketplaceRuntimeImpactSchema.parse(await response.json());
}

async function setEnabled(request: APIRequestContext, origin: string, enabled: boolean): Promise<void> {
	const response = await request.patch(`${origin}${marketplace}/plugins/${encodeURIComponent(pluginId)}`, {
		data: enabled
			? { enabled: true }
			: { enabled: false, impactRevision: (await previewRuntimeImpact(request, origin)).revision },
	});
	expect(response.status()).toBe(202);
	const { id } = MarketplaceOperationSchema.parse(await response.json());
	await expect
		.poll(async () => {
			const current = await request.get(`${origin}${marketplace}/operations/${id}`);
			return MarketplaceOperationSchema.parse(await current.json()).state;
		})
		.toBe('succeeded');
}

const cdp = process.env.NEXUS_TEST_CDP;
const bind = cdp ? new URL(process.env.NEXUS_TEST_CDP_ORIGIN!).hostname : '127.0.0.1';
const peer = cdp ? new URL(cdp).hostname : bind;
if (isIP(bind) !== 4 || isIP(peer) !== 4) throw new Error('Invalid isolated browser binding');

function frontendOrigin(server: Awaited<ReturnType<typeof preview>>) {
	return 'http://' + bind + ':' + (server.httpServer.address() as AddressInfo).port;
}

async function serveFrontend(app: GoHost) {
	return preview({
		logLevel: 'error',
		build: { outDir: browserFrontendDirectory() },
		plugins: [
			{
				name: 'isolated-browser-peer',

				configurePreviewServer(server) {
					server.middlewares.use((req, res, next) => {
						if (req.socket.remoteAddress === peer || req.socket.remoteAddress === bind) next();
						else {
							res.statusCode = 403;
							res.end();
						}
					});
					server.httpServer.prependListener('upgrade', (req, socket) => {
						if (req.socket.remoteAddress !== peer && req.socket.remoteAddress !== bind) socket.destroy();
					});
				},
			},
		],
		preview: { host: bind, port: 0, proxy: { '/api': backendProxy(await app.start()) } },
	});
}

test('Chrome 应用标题栏颜色即时更新，重新打开后保留并支持恢复默认', async ({ page }) => {
	const directory = await mkdtemp(join(tmpdir(), 'nexus-window-color-'));
	const app = new GoHost(join(directory, 'data'));
	let server: Awaited<ReturnType<typeof preview>> | undefined;
	try {
		server = await serveFrontend(app);
		const origin = frontendOrigin(server);
		await page.goto(origin);
		const meta = page.locator('meta[name="theme-color"]');
		await expect(meta).toHaveAttribute('content', '#343a40');
		const manifest = await (await page.request.get(origin + '/manifest.json')).json();
		expect(manifest).toMatchObject({ display: 'standalone', start_url: '/', theme_color: '#343a40' });
		for (const size of [192, 512]) {
			const icon = manifest.icons.find((entry: { sizes: string }) => entry.sizes === `${size}x${size}`);
			expect((await page.request.get(new URL(icon.src, origin).href)).headers()['content-type']).toMatch(
				/^image\/png/u,
			);
		}
		await page.getByRole('textbox', { name: 'Username' }).fill('owner');
		await page.getByLabel('Password', { exact: true }).fill('color-test-password');
		await page.getByRole('button', { name: 'Create account', exact: true }).click();
		const settingsButton = page.getByRole('button', { name: 'Settings', exact: true });
		const settings = page
			.getByRole('region', { name: 'Settings', exact: true })
			.and(page.locator('[data-window-id]'));
		const appearance = settings.getByRole('region', { name: 'Interface', exact: true });
		const color = appearance.getByLabel('Browser theme color', { exact: true });
		await settingsButton.click();
		const saved = page.waitForResponse(
			(response) => response.url().endsWith(settingsBase) && response.request().method() === 'PATCH',
		);
		await color.fill('#345d8a');
		await expect(meta).toHaveAttribute('content', '#345d8a');
		expect(SettingsSnapshotSchema.parse(await (await saved).json()).preferences.windowThemeColor).toBe('#345d8a');
		await page.reload();
		await expect(meta).toHaveAttribute('content', '#345d8a');
		await page.setViewportSize({ width: 320, height: 800 });
		await settingsButton.click();
		await expect(color).toHaveValue('#345d8a');
		const resetButton = appearance.getByRole('button', { name: 'Reset to default', exact: true });
		const [colorBox, resetBox] = await Promise.all([color.boundingBox(), resetButton.boundingBox()]);
		expect(await color.evaluate((input) => input.clientWidth)).toBeGreaterThanOrEqual(20);
		expect(resetBox!.x).toBeGreaterThan(colorBox!.x + colorBox!.width);
		expect(resetBox!.y + resetBox!.height / 2).toBeCloseTo(colorBox!.y + colorBox!.height / 2, 0);
		const reset = page.waitForResponse(
			(response) => response.url().endsWith(settingsBase) && response.request().method() === 'PATCH',
		);
		await resetButton.click();
		await expect(color).toBeFocused();
		await expect(meta).toHaveAttribute('content', '#343a40');
		expect(SettingsSnapshotSchema.parse(await (await reset).json()).preferences.windowThemeColor).toBeNull();
		await expect(color).toHaveValue('#343a40');
	} finally {
		await page.close();
		try {
			await Promise.all([server?.close(), app.close()]);
		} finally {
			await rm(directory, { recursive: true, force: true });
		}
	}
});

test('已安装插件的加载与撤销，以及内置设置和备份恢复', async ({ page, playwright }) => {
	test.setTimeout(60_000);
	const directory = await mkdtemp(join(tmpdir(), 'nexus-installed-browser-'));
	const repository = new TestRepository();
	const app = new GoHost(join(directory, 'data'));
	let server: Awaited<ReturnType<typeof preview>> | undefined;
	let anonymous: APIRequestContext | undefined;
	let downloadSession: CDPSession | undefined;

	let releaseImports: () => void = () => {};

	try {
		await repository.open(directory);
		server = await serveFrontend(app);
		const origin = frontendOrigin(server);
		anonymous = await playwright.request.newContext();
		expect(
			(await anonymous.get(`${origin}/api/auth/state`, { headers: { origin: 'http://other.invalid' } })).status(),
		).toBe(403);

		const operator = await playwright.request.newContext();
		try {
			const setup = await operator.post(origin + '/api/auth/initialize', {
				data: { username: 'owner', password: 'test-password' },
			});
			expect(setup.status()).toBe(201);
			await repository.install(operator, origin, '1.0.0');
		} finally {
			await operator.dispose();
		}

		const isEntry = (response: { url(): string }) => {
			const path = new URL(response.url()).pathname;
			return path.includes('/frontends/') && path.endsWith('/index.mjs');
		};

		const frontendTopic = stateTopicKey(PluginFrontendsTopic);
		let snapshots = 0;
		let resyncs = 0;
		let settingsSubscriptions = 0;
		await page.routeWebSocket('**/api/state/ws', (client) => {
			const host = client.connectToServer();
			host.onMessage((data) => {
				const frame = StateMessageSchema.parse(JSON.parse(String(data)));
				// 模拟丢帧后收到增量消息，客户端必须重取当前快照。
				if (frame.type === 'snapshot' && stateTopicKey(frame.topic) === frontendTopic && ++snapshots === 2) {
					client.send(
						JSON.stringify({
							type: 'patch',
							topic: frame.topic,
							instanceId: frame.instanceId,
							changes: [],
							baseRevision: frame.revision,
							revision: frame.revision + 1,
						}),
					);
				} else client.send(data);
			});
			client.onMessage((data) => {
				const command = StateCommandSchema.parse(JSON.parse(String(data)));
				if (command.type === 'resync' && stateTopicKey(command.topic) === frontendTopic) resyncs++;
				if (command.type === 'subscribe' && stateTopicKey(command.topic) === stateTopicKey(SettingsTopic))
					settingsSubscriptions++;
				host.send(data);
			});
		});
		const sharedImports = new Promise<void>((resolve) => (releaseImports = resolve));
		let importRequests = 0;
		await page.route('**/assets/plugin-imports-*.js', async (route) => {
			importRequests++;
			await sharedImports;
			await route.continue();
		});
		await page.goto(origin);
		await page.getByRole('textbox', { name: 'Username' }).fill('owner');
		await expect(page).toHaveURL(origin + '/login');
		await page.getByLabel('Password', { exact: true }).fill('test-password');
		expect(importRequests).toBe(0);
		const login = page.getByRole('button', { name: 'Sign in', exact: true });
		const signedIn = page.waitForResponse(
			async (response) =>
				response.url() === origin + '/api/auth/state' &&
				response.ok() &&
				(await response.json()).account?.id === 'owner',
		);
		await login.click();
		await signedIn;
		await expect.poll(() => importRequests).toBe(1);
		await expect(login).toHaveAttribute('aria-busy', 'true');
		await expect(page).toHaveURL(origin + '/login');
		await expect(page.locator('.app-startup')).toHaveCount(0);
		await expect(page.getByRole('button', { name: 'Settings', exact: true })).toHaveCount(0);
		const firstResponse = page.waitForResponse(isEntry);
		releaseImports();
		const result = await firstResponse;
		await expect(page.getByRole('button', { name: 'Settings', exact: true })).toBeVisible();
		await expect(page).toHaveURL(origin + '/');
		expect(result.status()).toBe(200);
		const firstURL = result.url();
		const etag = result.headers()['etag'];
		expect(etag).toBeTruthy();
		expect(result.headers()['cache-control']).toBe('private, no-cache');
		const conditional = { headers: { 'if-none-match': etag! } };
		const cached = await page.request.get(firstURL, conditional);
		expect(cached.status()).toBe(304);
		expect((await cached.body()).length).toBe(0);
		expect((await anonymous.get(firstURL, conditional)).status()).toBe(401);
		expect((await page.request.head(firstURL)).headers()['content-type']).toMatch(/javascript/u);
		expect((await page.request.get(new URL('styles/demo.css', firstURL).href)).headers()['content-type']).toMatch(
			/^text\/css/u,
		);
		expect((await page.request.get(new URL('external.js', firstURL).href)).status()).toBe(404);
		expect((await page.request.get(new URL('package.json', firstURL).href)).status()).toBe(404);

		const widget = page.getByRole('region', { name: 'Counter Widget' });
		await widget.getByRole('button', { name: 'Increment' }).click();
		await expect(widget.getByText('Count: 1')).toBeVisible();
		await page.getByRole('button', { name: 'Settings', exact: true }).click();
		const settings = page
			.getByRole('region', { name: 'Settings', exact: true })
			.and(page.locator('[data-window-id]'));
		const html = page.locator('html');
		await page.emulateMedia({ colorScheme: 'light', reducedMotion: 'no-preference' });
		await settings.getByRole('button', { name: 'Dark', exact: true }).click();
		await expect(html).toHaveAttribute('data-ui-mode', 'dark');
		await expect
			.poll(
				async () =>
					SettingsSnapshotSchema.parse(await (await page.request.get(origin + settingsBase)).json())
						.preferences.theme,
			)
			.toBe('dark');
		await settings.getByRole('button', { name: 'Close application' }).click();
		await page.getByRole('button', { name: 'Backup and Restore', exact: true }).click();
		const backup = page.getByRole('region', { name: 'Backup and Restore', exact: true });
		const exportPanel = backup.locator('.nexus-backup__sections').getByRole('region', { name: 'Export' });
		// Use a fresh directory for every run; existing filenames may be renamed by Chrome.
		const remoteDownloadDir = process.env.NEXUS_TEST_CDP_DOWNLOAD_DIR;
		if (remoteDownloadDir) {
			if (!cdp || !/^[a-z]:[\\/]/iu.test(remoteDownloadDir))
				throw new Error('Remote download assertions require a disposable absolute Windows directory');
			downloadSession = await page.context().browser()!.newBrowserCDPSession();
			const session = await page.context().newCDPSession(page);
			try {
				const { targetInfo } = await session.send('Target.getTargetInfo');
				const { browserContextIds } = await downloadSession.send('Target.getBrowserContexts');
				if (!targetInfo.browserContextId || !browserContextIds.includes(targetInfo.browserContextId))
					throw new Error('Download behavior must be scoped to a disposable context');
				await downloadSession.send('Browser.setDownloadBehavior', {
					behavior: 'allow',
					browserContextId: targetInfo.browserContextId,
					downloadPath: remoteDownloadDir,
					eventsEnabled: true,
				});
			} finally {
				await session.detach();
			}
		}

		await exportPanel.getByLabel('Password').fill('test-backup-password');
		const exported = page.waitForResponse(
			(response) =>
				new URL(response.url()).pathname === backupBase + '/export' && response.request().method() === 'POST',
		);
		const download = page.waitForEvent('download');
		await exportPanel.getByRole('button', { name: 'Export', exact: true }).click();
		const archive = await download;
		expect(archive.suggestedFilename()).toBe('nexus-backup.json');
		const response = await exported;
		expect(response.status()).toBe(200);
		const archiveData = BackupFileSchema.parse(await response.json());
		const archivePath = join(directory, 'nexus-backup.json');
		if (remoteDownloadDir) {
			const deadline = new AbortController();
			try {
				expect(
					await Promise.race([
						archive.failure(),
						delay(30000, undefined, { signal: deadline.signal }).then(() => {
							throw new Error('Remote download timed out');
						}),
					]),
				).toBeNull();
			} finally {
				deadline.abort();
			}
			const verifier = await page.context().newPage();
			try {
				await verifier.goto(origin);
				await verifier.setContent('<input type="file" id="fixture-download">');
				const session = await verifier.context().newCDPSession(verifier);
				try {
					const { root } = await session.send('DOM.getDocument');
					const { nodeId } = await session.send('DOM.querySelector', {
						nodeId: root.nodeId,
						selector: '#fixture-download',
					});
					await session.send('DOM.setFileInputFiles', {
						nodeId,
						files: [win32.join(remoteDownloadDir, 'nexus-backup.json')],
					});
					const expected = JSON.stringify(archiveData);
					const checked = await verifier
						.locator('input')
						.evaluate(async (input: HTMLInputElement, expected) => {
							const file = input.files?.[0];
							return { size: file?.size, matches: file ? (await file.text()) === expected : false };
						}, expected);
					expect(checked).toEqual({ size: Buffer.byteLength(expected), matches: true });
				} finally {
					await session.detach();
				}
			} finally {
				await verifier.close();
			}
			await writeFile(archivePath, JSON.stringify(archiveData));
		} else if (cdp) await writeFile(archivePath, JSON.stringify(archiveData));
		else await archive.saveAs(archivePath);
		expect(BackupFileSchema.parse(JSON.parse(await readFile(archivePath, 'utf8')))).toEqual(archiveData);

		const changed = await page.request.patch(origin + settingsBase, { data: { theme: 'light' } });
		expect(changed.ok()).toBe(true);
		expect(SettingsSnapshotSchema.parse(await changed.json()).preferences.theme).toBe('light');
		await expect(html).toHaveAttribute('data-ui-mode', 'light');

		const file = backup.getByLabel('Choose a backup file');
		const importPanel = backup.locator('.nexus-backup__sections').getByRole('region', { name: 'Import' });
		const previewButton = importPanel.getByRole('button', { name: 'Preview restore', exact: true });
		const preview = page.getByRole('dialog', { name: 'Preview restore', exact: true });
		const toast = page.locator('[data-ui="toast"]');

		await importPanel.getByLabel('Password').fill('wrong-password');
		for (const [name, contents] of [
			['broken.json', '{'],
			['unsupported-version.json', JSON.stringify({ ...archiveData, format: 0 })],
		] as const) {
			await file.setInputFiles({ name, mimeType: 'application/json', buffer: Buffer.from(contents) });
			await previewButton.click();
			await expect(toast.getByText('This backup file is invalid.')).toBeVisible();
			await expect(preview).toHaveCount(0);
			await toast.getByRole('button', { name: 'Dismiss', exact: true }).click();
			await expect(toast.getByText('This backup file is invalid.')).toHaveCount(0);
		}
		await file.setInputFiles({
			name: 'nexus-backup.json',
			mimeType: 'application/json',
			buffer: await readFile(archivePath),
		});
		await previewButton.click();
		await expect(toast.getByText('Could not open the backup with this password.')).toBeVisible();
		await expect(preview).toHaveCount(0);
		await expect(html).toHaveAttribute('data-ui-mode', 'light');

		await importPanel.getByLabel('Password').fill('test-backup-password');
		await previewButton.click();
		await expect(preview.getByText('@nexus-terminal/settings · 1 row')).toBeVisible();
		expect(
			SettingsSnapshotSchema.parse(await (await page.request.get(origin + settingsBase)).json()).preferences
				.theme,
		).toBe('light');
		await preview.getByRole('button', { name: 'Cancel', exact: true }).click();
		await expect(preview).toHaveCount(0);
		await expect(previewButton).toBeFocused();
		await expect(html).toHaveAttribute('data-ui-mode', 'light');
		expect(
			SettingsSnapshotSchema.parse(await (await page.request.get(origin + settingsBase)).json()).preferences
				.theme,
		).toBe('light');
		await previewButton.click();
		await expect(preview.getByText('@nexus-terminal/settings · 1 row')).toBeVisible();
		await preview.getByRole('button', { name: 'Overwrite and restore', exact: true }).click();
		await expect(preview).toHaveCount(0);
		await expect(toast.getByText('Restore complete.', { exact: true })).toBeVisible();
		await expect(backup.getByRole('status')).toHaveCount(0);
		await expect(html).toHaveAttribute('data-ui-mode', 'dark');
		expect(
			SettingsSnapshotSchema.parse(await (await page.request.get(origin + settingsBase)).json()).preferences
				.theme,
		).toBe('dark');
		await backup.getByRole('button', { name: 'Close application' }).press('Enter');
		await expect(backup).toHaveCount(0);
		await page.getByRole('button', { name: 'Logs', exact: true }).click();
		const logs = page.getByRole('region', { name: 'Logs', exact: true });
		const searchLogs = logs.getByRole('searchbox', { name: 'Search messages, sources or event codes' });
		const level = logs.getByRole('combobox', { name: 'Log level' });
		await searchLogs.fill('BACKUP_FILE_INVALID');
		const failedBackups = logs.locator('.log-row').filter({ hasText: 'This backup file is invalid.' });
		await expect(failedBackups).toHaveCount(2);
		const failedBackup = failedBackups.first();
		await expect(failedBackup).toBeVisible();
		await failedBackup.locator('summary').press('Enter');
		await expect(failedBackup.locator('dd').filter({ hasText: 'BACKUP_FILE_INVALID' })).toBeVisible();
		await failedBackup.locator('summary').press('Enter');
		await expect(failedBackup.locator('summary')).toBeFocused();
		await level.click();
		await page.getByRole('option', { name: 'Info', exact: true }).click();
		await expect(logs.getByText('No matching logs', { exact: true })).toBeVisible();
		await searchLogs.fill('BACKUP_RESTORED');
		await expect(logs.locator('.log-row').filter({ hasText: 'Restore complete.' })).toBeVisible();
		await logs.getByRole('button', { name: 'Clear logs', exact: true }).click();
		await expect(logs.getByText('No logs yet', { exact: true })).toBeVisible();
		await expect(logs.getByRole('button', { name: 'Clear logs', exact: true })).toBeDisabled();
		await logs.getByRole('button', { name: 'Close application' }).press('Enter');
		await expect(logs).toHaveCount(0);
		await page.getByRole('button', { name: 'Settings', exact: true }).click();
		const themeSource = settings.getByRole('combobox', { name: 'Theme source' });
		await themeSource.click();
		await page.getByRole('option', { name: 'Fixture theme' }).click();
		await expect(html).toHaveCSS('--ui-primary', '#123456');
		await themeSource.click();
		await page.getByRole('option', { name: 'Theme: Built-in', exact: true }).click();
		await expect(html).not.toHaveCSS('--ui-primary', '#123456');
		await themeSource.click();
		await page.getByRole('option', { name: 'Fixture theme' }).click();

		await settings.getByRole('button', { name: 'Light', exact: true }).click();
		await expect(html).toHaveAttribute('data-ui-mode', 'light');
		await settings.getByRole('button', { name: 'System', exact: true }).click();
		await page.emulateMedia({ colorScheme: 'dark' });
		await expect(html).toHaveAttribute('data-ui-mode', 'dark');
		await page.emulateMedia({ colorScheme: 'light' });
		await expect(html).toHaveAttribute('data-ui-mode', 'light');

		await settings.getByRole('button', { name: 'Windows & controls', exact: true }).click();
		await settings.getByRole('combobox', { name: 'Escape key action' }).click();
		await page.getByRole('option', { name: 'Close app', exact: true }).click();
		await expect
			.poll(
				async () =>
					SettingsSnapshotSchema.parse(await (await page.request.get(origin + settingsBase)).json())
						.preferences.escapeAction,
			)
			.toBe('close');
		await expect(page.locator('[data-ui="select-content"]')).toHaveCount(0);
		await settings.getByRole('button', { name: 'Interface', exact: true }).click();
		const focusedControl = settings.getByRole('button', { name: 'System', exact: true });
		await focusedControl.focus();
		const toastStack = page.locator('[data-ui="toast-stack"]');
		// 待处理的备份通知优先响应 Escape。退出动画仍可在队列清空后播放。
		for (let remaining = 4; remaining > 0; remaining--) {
			if ((await toastStack.getAttribute('data-count')) === '0') break;
			await page.keyboard.press('Escape');
			await expect(settings).toBeVisible();
		}
		await expect(toastStack).toHaveAttribute('data-count', '0');
		await page.keyboard.press('Escape');
		await expect(settings).toHaveCount(0);
		await page.getByRole('button', { name: 'Settings', exact: true }).click();
		await settings.getByRole('button', { name: 'Windows & controls', exact: true }).click();
		const motion = page.getByRole('switch', { name: 'Motion effects' });
		const speed = page.getByRole('slider', { name: 'Animation speed' });
		await speed.press('ArrowRight');
		await expect(speed).toHaveAttribute('aria-valuenow', '1.3');
		await expect(page.locator('html')).toHaveCSS('--ui-motion-speed', '1.3');
		await motion.click();
		await expect(page.locator('html')).toHaveAttribute('data-ui-motion', 'reduced');
		await expect(speed).toHaveAttribute('data-disabled', '');
		await settings.getByRole('button', { name: 'Interface', exact: true }).click();
		await page.getByRole('combobox', { name: 'Language' }).click();
		await page.getByRole('option', { name: '简体中文' }).click();
		await page.getByRole('button', { name: '窗口与操作', exact: true }).click();
		await expect(page.getByRole('switch', { name: '动态效果', exact: true })).not.toBeChecked();
		await page.getByRole('region', { name: '设置', exact: true }).getByRole('button', { name: '关闭应用' }).click();
		await expect(widget.getByText('计数：1')).toBeVisible();
		await expect
			.poll(
				async () =>
					SettingsSnapshotSchema.parse(await (await page.request.get(origin + settingsBase)).json())
						.preferences.locale,
			)
			.toBe('zh');
		const saved = SettingsSnapshotSchema.parse(await (await page.request.get(origin + settingsBase)).json());
		expect(saved.preferences).toEqual({
			locale: 'zh',
			theme: 'system',
			themeId: JSON.stringify([pluginId, 'fixture']),
			motionEffects: false,
			animationSpeed: 1.3,
			escapeAction: 'close',
			wallpaper: 'silk',
			windowTitlebarSize: 'standard',
			dialogTitlebarSize: 'standard',
			windowThemeColor: null,
		});
		const secondTab = await page.context().newPage();
		try {
			await secondTab.goto(origin);
			await expect(secondTab.locator('html')).toHaveAttribute('lang', 'zh');
			await expect(secondTab.locator('html')).toHaveAttribute('data-ui-motion', 'reduced');
			await expect(secondTab.locator('html')).toHaveCSS('--ui-motion-speed', '1.3');
			await expect(secondTab.locator('html')).toHaveCSS('--ui-primary', '#123456');
		} finally {
			await secondTab.close();
		}

		await setEnabled(page.request, origin, false);
		await expect(widget).toHaveCount(0);
		await expect(html).not.toHaveCSS('--ui-primary', '#123456');
		expect(resyncs).toBe(1);
		expect((await page.request.get(firstURL, conditional)).status()).toBe(404);

		await repository.install(page.request, origin, '2.0.0');
		const secondResponse = page.waitForResponse(isEntry);
		await setEnabled(page.request, origin, true);
		const installed = await secondResponse;
		expect(installed.status()).toBe(200);
		expect(installed.url()).not.toBe(firstURL);
		await expect(widget.getByText('计数：0')).toBeVisible();
		await expect(html).toHaveCSS('--ui-primary', '#123456');
		expect((await page.request.get(firstURL)).status()).toBe(404);

		await page.getByRole('button', { name: '设置', exact: true }).click();
		await page.getByRole('button', { name: '账户', exact: true }).click();
		await page.getByRole('button', { name: '修改密码', exact: true }).click();
		const passwordDialog = page.getByRole('dialog', { name: '修改密码', exact: true });
		await passwordDialog.getByLabel('当前密码', { exact: true }).fill('test-password');
		await passwordDialog.getByLabel('新密码', { exact: true }).fill('updated-test-password');
		await passwordDialog.getByLabel('确认新密码', { exact: true }).fill('updated-test-password');
		await passwordDialog.getByRole('button', { name: '保存密码', exact: true }).click();
		await expect(passwordDialog).toBeHidden();
		await expect(page.getByText('密码已修改。', { exact: true })).toBeVisible();
		await expect.poll(() => settingsSubscriptions).toBe(2);
		await expect(widget).toBeVisible();
		await expect.poll(async () => (await page.request.get(origin + settingsBase)).status()).toBe(200);
		await page.getByRole('button', { name: '退出登录' }).click();
		await expect(widget).toHaveCount(0);
		await expect(page.getByRole('button', { name: '登录', exact: true })).toBeVisible();
		expect((await page.request.get(installed.url())).status()).toBe(401);
	} finally {
		releaseImports();
		await downloadSession?.detach().catch(() => undefined);
		await page.close();
		try {
			await Promise.all([server?.close(), anonymous?.dispose(), repository.close()]);
		} finally {
			try {
				await app.close();
			} finally {
				await rm(directory, { recursive: true, force: true });
			}
		}
	}
});

test('插件市场加载真实仓库，刷新失败保留目录，编辑和移除同步卡片', async ({ page }) => {
	const resources = new AsyncDisposableStack();
	const directory = await mkdtemp(join(tmpdir(), 'nexus-repository-browser-'));
	resources.defer(() => rm(directory, { recursive: true, force: true }));
	const app = new GoHost(join(directory, 'data'));
	resources.defer(() => app.close());
	let version = '1.0.0';
	let valid = true;
	const requests: string[] = [];
	const readStarted = Promise.withResolvers<void>();
	const releaseOldReads = Promise.withResolvers<void>();
	const repository = createServer((request, response) => {
		const path = request.url ?? '/';
		requests.push(path);
		if (path !== '/catalog.json' && path !== '/replacement.json') {
			response.writeHead(404).end();
			return;
		}

		const id = path === '/catalog.json' ? '@test/repository-fixture' : '@test/replacement-fixture';
		response.setHeader('content-type', 'application/json');
		response.end(
			JSON.stringify(
				valid
					? [
							{
								id,
								versions: [
									{
										package: {
											name: id,
											version,
											type: 'module',
											peerDependencies: { 'nexus-terminal': '^' + hostVersion },
											nexus: { kind: 'extension', entry: { frontend: 'index.mjs' } },
										},
										distributions: [
											{
												tarball: 'http://' + request.headers.host + '/artifact.tgz',
												integrity: 'sha512-fixture',
											},
										],
									},
								],
							},
						]
					: { invalid: true },
			),
		);
	});
	resources.defer(() => {
		repository.closeAllConnections();
		if (repository.listening)
			return new Promise<void>((resolve, reject) => {
				repository.close((cause) => (cause ? reject(cause) : resolve()));
			});
	});

	try {
		repository.listen(0, '127.0.0.1');
		await once(repository, 'listening');
		const source = 'http://127.0.0.1:' + (repository.address() as AddressInfo).port;

		const frontend = await serveFrontend(app);
		resources.defer(() => frontend.close());
		resources.defer(() => page.close());
		const origin = frontendOrigin(frontend);
		expect(
			(
				await page.request.post(origin + '/api/auth/initialize', {
					data: { username: 'owner', password: 'test-password' },
				})
			).status(),
		).toBe(201);

		// 暂缓变更前的目录读取，验证添加仓库后仍会启动一次新的读取。
		let holdOldReads = true;
		await page.route('**/api/plugins/' + encodeURIComponent(MarketplacePluginId) + '/plugins', async (route) => {
			if (!holdOldReads) return route.continue();
			const reply = await route.fetch();
			readStarted.resolve();
			await releaseOldReads.promise;
			await route.fulfill({ response: reply }).catch(() => undefined);
		});

		await page.goto(origin);
		await page.getByRole('button', { name: 'Plugin Marketplace', exact: true }).click();
		const market = page.getByRole('region', { name: 'Plugin Marketplace', exact: true });
		const sources = market.getByRole('button', { name: 'Repositories', exact: true });
		await readStarted.promise;
		await sources.click();
		const repositories = market.getByRole('region', { name: 'Repositories', exact: true });
		await repositories.getByRole('textbox', { name: 'Repository catalog URL' }).fill(source + '/catalog.json');
		holdOldReads = false;
		await repositories.getByRole('button', { name: 'Add repository' }).click();

		const initial = market.getByRole('button', { name: 'View Repository Fixture', exact: true });
		const discover = market.getByRole('button', { name: 'Discover', exact: true });

		async function showVersion(expected: string) {
			await discover.click();
			await initial.click();
			const details = market.getByRole('region', { name: 'Repository Fixture', exact: true });
			await expect(details.getByRole('combobox', { name: 'Version', exact: true })).toContainText(
				expected + ' ·',
			);
			await details.getByRole('button', { name: 'Discover', exact: true }).click();
			await expect(details).toHaveCount(0);
			await sources.click();
		}

		await expect(repositories.getByText('127.0.0.1', { exact: true })).toBeVisible();
		const address = repositories.getByRole('group', { name: source + '/catalog.json', exact: true });
		await expect(address).toBeVisible();
		await expect(address).toHaveText(new URL(source).host + '/catalog.json');
		releaseOldReads.resolve();
		await showVersion('1.0.0');
		expect(requests).toEqual(['/catalog.json']);

		const refresh = repositories.getByRole('button', { name: 'Refresh 127.0.0.1', exact: true });
		version = '1.1.0';
		await refresh.click();
		await expect(refresh).toBeEnabled();
		await showVersion('1.1.0');

		valid = false;
		await refresh.click();
		await expect(
			page.locator('[data-ui="toast"]').getByText('The repository returned an invalid catalog.'),
		).toBeVisible();
		await showVersion('1.1.0');

		valid = true;
		await repositories.getByRole('button', { name: 'More actions for 127.0.0.1', exact: true }).click();
		await page.getByRole('menuitem', { name: 'Edit repository', exact: true }).click();
		const edit = page.getByRole('dialog', { name: 'Edit repository' });
		await edit.getByRole('textbox', { name: 'Repository name' }).fill('Local fixtures');
		await edit.getByRole('textbox', { name: 'Repository catalog URL' }).fill(source + '/replacement.json');
		await edit.getByRole('button', { name: 'Save', exact: true }).click();
		await expect(edit).toHaveCount(0);
		await expect(repositories.getByText('Local fixtures', { exact: true })).toBeVisible();
		const replacement = market.getByRole('button', { name: 'View Replacement Fixture', exact: true });
		await discover.click();
		await expect(initial).toHaveCount(0);
		await expect(replacement).toHaveCount(0);
		await sources.click();
		const refreshReplacement = repositories.getByRole('button', { name: 'Refresh Local fixtures', exact: true });
		await refreshReplacement.click();
		await expect(refreshReplacement).toBeEnabled();
		await discover.click();
		await expect(replacement).toBeVisible();
		await sources.click();

		await repositories.getByRole('button', { name: 'More actions for Local fixtures', exact: true }).click();
		await page.getByRole('menuitem', { name: 'Remove repository', exact: true }).click();
		const removal = page.getByRole('dialog', { name: 'Remove repository' });
		await removal.getByRole('contentinfo').getByRole('button', { name: 'Remove repository', exact: true }).click();
		await expect(removal).toHaveCount(0);
		await expect(repositories.getByText('Local fixtures')).toHaveCount(0);
		await discover.click();
		await expect(replacement).toHaveCount(0);
		expect(requests).toEqual(['/catalog.json', '/catalog.json', '/catalog.json', '/replacement.json']);
	} finally {
		releaseOldReads.resolve();
		await resources.disposeAsync();
	}
});

function browserPackage(id: string, displayName: string, optionalServices?: Record<string, string>) {
	return {
		id,
		versions: ['1.0.0'],

		async build(root: string, version: string) {
			await mkdir(join(root, 'dist'), { recursive: true });
			await writeFile(
				join(root, 'package.json'),
				JSON.stringify({
					name: id,
					version,
					displayName,
					description: optionalServices ? undefined : 'Adds export actions to Fixture View.',
					type: 'module',
					peerDependencies: { 'nexus-terminal': '^' + hostVersion },
					nexus: {
						kind: optionalServices ? 'application' : 'extension',
						entry: { frontend: 'dist/index.mjs' },
						optionalServices,
					},
				}),
			);
			await writeFile(
				join(root, 'dist/index.mjs'),
				"export function activate(context) { context.self.readiness.set({state:'ready'}); }",
			);
		},
	};
}

for (const single of [false, true]) {
	test(`市场首次安装可选功能：${single ? '窄屏取消勾选，预览失败重试仍只装主插件' : '桌面默认勾选，一次合装可用插件'}`, async ({
		page,
	}) => {
		await using resources = new AsyncDisposableStack();
		const directory = await mkdtemp(join(tmpdir(), 'nexus-marketplace-optional-'));
		resources.defer(() => rm(directory, { recursive: true, force: true }));
		const repository = new TestRepository();
		resources.defer(() => repository.close());
		const id = '@test/view';
		const provider = '@test/feature';
		const missing = '@test/unavailable-feature';
		await repository.open(directory, [
			browserPackage(id, 'Fixture View', { [provider]: '^1.0.0', [missing]: '^1.0.0' }),
			browserPackage(provider, 'Fixture Feature'),
		]);
		const app = new GoHost(join(directory, 'data'));
		resources.defer(() => app.close());
		const frontend = await serveFrontend(app);
		resources.defer(() => frontend.close());
		resources.defer(() => page.close());
		const origin = frontendOrigin(frontend);
		const setup = await page.request.post(origin + '/api/auth/initialize', {
			data: { username: 'owner', password: 'test-password' },
		});
		expect(setup.status()).toBe(201);
		await repository.register(page.request, origin);

		const submissions: unknown[] = [];
		page.on('request', (request) => {
			if (request.url().endsWith(marketplace + '/install')) submissions.push(request.postDataJSON());
		});
		await page.setViewportSize({ width: single ? 320 : 1280, height: 740 });
		await page.emulateMedia({ reducedMotion: 'reduce', colorScheme: 'light' });
		await page.goto(origin);
		await page.getByRole('button', { name: 'Plugin Marketplace', exact: true }).click();
		await page.getByRole('button', { name: 'View Fixture View', exact: true }).click();
		const previewURL = '**' + marketplace + '/install-plan';
		const recommended = page.waitForResponse(previewURL);
		const details = page.getByRole('region', { name: 'Fixture View', exact: true });
		await details.getByRole('button', { name: 'Install now', exact: true }).click();
		const initial = await recommended;
		expect(initial.request().postDataJSON()).toMatchObject({ pluginId: id, recommendOptional: true });
		let plan = MarketplaceInstallPlanSchema.parse(await initial.json());
		expect(plan.blockers).toEqual([]);
		expect(plan.steps.map((step) => step.package.name).sort()).toEqual([provider, id]);

		const feature = details.getByRole('checkbox', { name: 'Fixture Feature', exact: true });
		const unavailable = details.getByRole('checkbox', { name: missing, exact: true });
		const confirm = details.getByRole('button', { name: 'Confirm install', exact: true });
		await expect(details.getByRole('heading', { name: 'Optional features', exact: true })).toBeVisible();
		await expect(feature).toBeChecked();
		await expect(feature).toHaveAccessibleDescription('Adds export actions to Fixture View.');
		await expect(unavailable).toHaveAccessibleDescription('No matching plugin in your repositories');
		await expect(unavailable).toBeDisabled();
		await expect(unavailable).not.toBeChecked();
		await expect(confirm).toBeEnabled();
		for (const colorScheme of ['light', 'dark'] as const) {
			await page.emulateMedia({ colorScheme });
			await expect(details).toHaveCSS('color-scheme', colorScheme);
			await expect(confirm).toBeInViewport({ ratio: 1 });
			expect(await confirm.evaluate((button) => button.scrollWidth <= button.clientWidth)).toBe(true);
			for (const checkbox of [feature, unavailable]) {
				await checkbox.scrollIntoViewIfNeeded();
				await expect(checkbox).toBeInViewport({ ratio: 1 });
				expect(
					await checkbox.evaluate((input: HTMLInputElement) => {
						const label = input.labels?.[0];
						if (!label) return false;
						const { left, right } = label.getBoundingClientRect();
						return left >= 0 && right <= window.innerWidth && label.scrollWidth <= label.clientWidth;
					}),
				).toBe(true);
			}
		}

		if (single) {
			// 只让改选后的首次预览失败，重试须保留显式空选择，并使用新计划确认。
			await page.route(previewURL, (route) => route.fulfill({ status: 503 }), { times: 1 });
			// 失败视图会卸载复选框，在请求和重试后的新视图中核验改选结果。
			const changed = page.waitForRequest(previewURL);
			await feature.click();
			expect((await changed).postDataJSON()).toMatchObject({ optionalServices: [] });
			const retry = details.getByRole('button', { name: 'Retry installation', exact: true });
			await expect(retry).toBeEnabled();
			const reloaded = page.waitForResponse(previewURL);
			await retry.click();
			const response = await reloaded;
			expect(response.request().postDataJSON()).toMatchObject({ optionalServices: [] });
			const updated = MarketplaceInstallPlanSchema.parse(await response.json());
			expect(updated.revision).not.toBe(plan.revision);
			expect(updated.steps.map((step) => step.package.name)).toEqual([id]);
			plan = updated;
			await expect(feature).not.toBeChecked();
			await expect(confirm).toBeEnabled();
		}

		expect(submissions).toHaveLength(0);
		await confirm.click();
		await details.getByRole('button', { name: 'Done', exact: true }).click({ timeout: 15000 });
		expect(submissions).toEqual([
			{
				target: plan.target,
				revision: plan.revision,
				observationId: expect.any(String),
				...(single ? {} : { optionalServices: [provider] }),
			},
		]);
		const installed = await page.request.get(origin + marketplace + '/plugins');
		const { items } = InstalledPluginListSchema.parse(await installed.json());
		expect(items.map((plugin) => plugin.pluginId).sort()).toEqual(single ? [id] : [provider, id]);
	});
}

test('插件市场安装、并发升级、停用、启用和卸载浏览器插件及依赖', async ({ page }) => {
	test.setTimeout(90000);
	await page.emulateMedia({ reducedMotion: 'reduce' });
	await using resources = new AsyncDisposableStack();
	const directory = await mkdtemp(join(tmpdir(), 'nexus-marketplace-lifecycle-'));
	resources.defer(() => rm(directory, { recursive: true, force: true }));
	const app = new GoHost(join(directory, 'data'));
	resources.defer(() => app.close());
	const id = '@test/lifecycle';
	const dependency = '@test/lifecycle-support';
	let catalog: unknown = [];
	const artifacts = new Map<string, Buffer>();
	const downloads: string[] = [];
	const rejectedDownloads: string[] = [];
	let rejectedPath: string | undefined;
	const repository = createServer((request, response) => {
		const path = request.url ?? '';
		if (path === '/catalog.json') {
			response.setHeader('content-type', 'application/json');
			response.end(JSON.stringify(catalog));
		} else if (path === rejectedPath) {
			rejectedDownloads.push(path);
			response.writeHead(404).end();
		} else if (artifacts.has(path)) {
			downloads.push(path);
			response.end(artifacts.get(path));
		} else response.writeHead(404).end();
	});
	resources.defer(() => {
		repository.closeAllConnections();
		if (repository.listening) return new Promise<void>((resolve) => repository.close(() => resolve()));
	});
	repository.listen(0, '127.0.0.1');
	await once(repository, 'listening');
	const source = 'http://127.0.0.1:' + (repository.address() as AddressInfo).port;

	async function pack(name: string, version: string, code: string, dependsOn: Record<string, string> = {}) {
		const root = join(directory, name, version);
		await mkdir(root, { recursive: true });
		await writeFile(
			join(root, 'package.json'),
			JSON.stringify({
				name,
				version,
				displayName: name === id ? 'Lifecycle Fixture' : 'Lifecycle Support',
				description: 'Installed package description for ' + version,
				type: 'module',
				peerDependencies: { 'nexus-terminal': '^' + hostVersion },
				nexus: { kind: 'extension', entry: { frontend: 'index.mjs' }, dependsOn },
			}),
		);
		await writeFile(join(root, 'index.mjs'), code);
		const manifest = JSON.parse(await readFile(join(root, 'package.json'), 'utf8'));
		const file = join(root, 'artifact.tgz');
		await createArchive({ cwd: root, file, gzip: true, prefix: 'package/' }, ['package.json', 'index.mjs']);
		const bytes = await readFile(file);
		const path = '/' + encodeURIComponent(name) + '-' + version + '.tgz';
		artifacts.set(path, bytes);
		return {
			package: manifest,
			distributions: [
				{ tarball: source + path, integrity: 'sha512-' + createHash('sha512').update(bytes).digest('base64') },
			],
		};
	}

	const code = "export function activate(context) { context.self.readiness.set({state:'ready'}); }";
	const support = await pack(dependency, '1.0.0', code);
	const first = await pack(id, '1.0.0', code, { [dependency]: '^1.0.0' });
	const second = await pack(id, '2.0.0', code, { [dependency]: '^1.0.0' });
	const prerelease = await pack(id, '3.0.0-beta.1', code, { [dependency]: '^1.0.0' });
	catalog = [
		{ id: dependency, versions: [support] },
		{ id, versions: [first, prerelease] },
	];
	const frontend = await serveFrontend(app);
	resources.defer(() => frontend.close());
	resources.defer(() => page.close());
	const origin = frontendOrigin(frontend);
	await page.goto(origin);
	await page.getByLabel('Username', { exact: true }).fill('fixture-owner');
	await page.getByLabel('Password', { exact: true }).fill('test-password');
	await page.getByRole('button', { name: 'Create account', exact: true }).click();
	await page.getByRole('button', { name: 'Plugin Marketplace', exact: true }).click();
	const market = page.getByRole('region', { name: 'Plugin Marketplace', exact: true });
	const manage = market.getByRole('button', { name: 'Manage installed plugins', exact: true });
	const discover = market.getByRole('button', { name: 'Discover', exact: true });
	const sources = market.getByRole('button', { name: 'Repositories', exact: true });
	await sources.click();
	const repositories = market.getByRole('region', { name: 'Repositories', exact: true });
	await repositories.getByRole('textbox', { name: 'Repository catalog URL' }).fill(source + '/catalog.json');
	await repositories.getByRole('button', { name: 'Add repository' }).click();
	await expect(repositories.getByText('127.0.0.1', { exact: true })).toBeVisible();
	await discover.click();
	const listing = market.getByRole('button', { name: 'View Lifecycle Fixture', exact: true });
	await listing.click();
	const fixtureView = market.getByRole('region', { name: 'Lifecycle Fixture', exact: true });
	await expect(fixtureView.getByRole('button', { name: 'Install now', exact: true })).toBeEnabled();
	expect(downloads).toEqual([]);
	await fixtureView.getByRole('button', { name: 'Install now', exact: true }).click();
	await fixtureView.getByRole('button', { name: 'Done', exact: true }).click({ timeout: 15000 });
	await expect(listing).toHaveCount(0);
	await manage.click();
	const card = market.locator(`[data-marketplace-plugin="${id}"] [data-status]`);
	await expect(card.locator('.installed-card__description')).toHaveText('Installed package description for 1.0.0');
	await expect(card).toHaveAttribute('data-status', 'available');
	await expect(card.getByRole('status')).toHaveCount(0);
	const manageCard = card
		.getByRole('button', { name: 'Manage Lifecycle Fixture', exact: true })
		.and(card.locator('.installed-card__hit'));
	await manageCard.focus();
	await manageCard.press('Enter');
	await expect(fixtureView.getByRole('definition').filter({ hasText: 'v1.0.0' })).toBeVisible();
	await fixtureView.getByRole('button', { name: 'Installed', exact: true }).click();
	await expect(fixtureView).toHaveCount(0);
	await expect(manageCard).toBeFocused();
	await expect(market.getByRole('searchbox')).toHaveValue('');
	expect(downloads).toHaveLength(2);
	catalog = [
		{ id: dependency, versions: [support] },
		{ id, versions: [first, second, prerelease] },
	];
	await sources.click();
	const refresh = repositories.getByRole('button', { name: 'Refresh 127.0.0.1', exact: true });
	await refresh.click();
	await expect(refresh).toBeEnabled();
	await manage.click();
	const update = card.getByRole('button', { name: 'Update Lifecycle Fixture to 2.0.0', exact: true });
	const updatePath = '/' + encodeURIComponent(id) + '-2.0.0.tgz';
	rejectedPath = updatePath;
	await update.click();
	const confirmUpgrade = fixtureView.getByRole('button', { name: 'Update to 2.0.0', exact: true });
	await confirmUpgrade.click();
	await expect(
		page.locator('[data-ui="toast"]').getByText('The plugin package could not be downloaded.', { exact: true }),
	).toBeVisible();
	expect(rejectedDownloads).toEqual([updatePath]);
	expect(downloads).toHaveLength(2);
	const failedInstallations = await page.request.get(origin + marketplace + '/plugins');
	expect(failedInstallations.ok()).toBe(true);
	expect(
		InstalledPluginListSchema.parse(await failedInstallations.json()).items.find((item) => item.pluginId === id),
	).toMatchObject({
		version: '1.0.0',
		enabled: true,
	});
	rejectedPath = undefined;
	const secondTab = await page.context().newPage();
	resources.defer(() => secondTab.close());
	await secondTab.emulateMedia({ reducedMotion: 'reduce' });
	await secondTab.goto(origin);
	await secondTab.getByRole('button', { name: 'Plugin Marketplace', exact: true }).click();
	const secondMarket = secondTab.getByRole('region', { name: 'Plugin Marketplace', exact: true });
	await secondMarket.getByRole('button', { name: 'Manage installed plugins', exact: true }).click();
	await secondMarket.getByRole('button', { name: 'Update Lifecycle Fixture to 2.0.0', exact: true }).click();
	const secondPlan = secondMarket.getByRole('region', { name: 'Lifecycle Fixture', exact: true });
	const retry = fixtureView.getByRole('button', { name: 'Retry installation', exact: true });
	const secondConfirm = secondPlan.getByRole('button', { name: 'Update to 2.0.0', exact: true });
	await page.bringToFront();
	await retry.click();
	await expect(confirmUpgrade).toBeEnabled();
	await expect(secondConfirm).toBeEnabled();
	// Both tabs resolve their plans before either installation POST reaches the host.
	const gate = Promise.withResolvers<void>();
	let submitted = 0;
	const confirmURL = '**' + marketplace + '/install';
	for (const tab of [page, secondTab]) {
		await tab.route(confirmURL, async (route) => {
			if (++submitted === 2) gate.resolve();
			await gate.promise;
			await route.continue();
		});
	}
	try {
		await page.bringToFront();
		await confirmUpgrade.click();
		await secondTab.bringToFront();
		await secondConfirm.click();
		await expect.poll(() => submitted).toBe(2);
		await expect
			.poll(
				async () => {
					const states = await Promise.all(
						(
							[
								[fixtureView, page],
								[secondPlan, secondTab],
							] as const
						).map(async ([dialog, tab]) => {
							if (await dialog.getByRole('button', { name: 'Done', exact: true }).isVisible())
								return 'success';
							if (
								await tab
									.locator('[data-ui="toast"]')
									.getByText('The plan changed. Preview it again.', { exact: true })
									.isVisible()
							)
								return 'stale';
							return 'pending';
						}),
					);
					return states.sort();
				},
				{ timeout: 15000 },
			)
			.toEqual(['stale', 'success']);
		if (await fixtureView.getByRole('button', { name: 'Done', exact: true }).isVisible()) {
			await page.bringToFront();
			await fixtureView.getByRole('button', { name: 'Done', exact: true }).click();
		} else {
			await page.bringToFront();
			await fixtureView.getByRole('button', { name: 'Installed', exact: true }).click();
		}
	} finally {
		gate.resolve();
		await secondTab.close();
		await page.unroute(confirmURL);
	}

	await manage.click();
	await expect(card.locator('.installed-card__description')).toHaveText('Installed package description for 2.0.0');
	expect(downloads).toHaveLength(3);

	const supportCard = market.locator(`[data-marketplace-plugin="${dependency}"] [data-status]`);
	const manageSupport = supportCard
		.getByRole('button', { name: 'Manage Lifecycle Support', exact: true })
		.filter({ hasText: 'Manage' });
	await manageSupport.click();
	const supportDetails = market.getByRole('region', { name: 'Lifecycle Support', exact: true });
	await supportDetails.getByRole('switch', { name: 'Enable plugin' }).click();
	const impactDialog = page.getByRole('dialog', { name: 'Disable plugin?', exact: true });
	await expect(impactDialog.getByRole('region', { name: 'Affected plugins' }).getByRole('listitem')).toHaveText([id]);
	await impactDialog.getByRole('button', { name: 'Cancel', exact: true }).click();
	await expect(impactDialog).toHaveCount(0);
	await expect(supportDetails.getByRole('switch', { name: 'Enable plugin' })).toBeChecked();
	await supportDetails.getByRole('button', { name: 'Installed', exact: true }).press('Enter');
	await manageCard.press('Enter');
	await expect(fixtureView.getByRole('definition').filter({ hasText: 'v2.0.0' })).toBeVisible();
	const enable = fixtureView.getByRole('switch', { name: 'Enable plugin' });
	await enable.click();
	const disable = page.getByRole('dialog', { name: 'Disable plugin?', exact: true });
	await expect(disable).toBeVisible();
	await disable.getByRole('button', { name: 'Cancel', exact: true }).click();
	await expect(disable).toHaveCount(0);
	await expect(enable).toBeChecked();
	await enable.click();
	await disable.getByRole('button', { name: 'Confirm', exact: true }).click();
	await expect(enable).not.toBeChecked();
	await expect(fixtureView.getByText('Disabled', { exact: true })).toBeVisible();
	await enable.click();
	await expect(enable).toBeChecked();
	await expect(fixtureView.getByText('Active', { exact: true })).toBeVisible();
	await fixtureView.getByRole('button', { name: 'Uninstall', exact: true }).click();
	const uninstall = market
		.locator('section')
		.filter({ has: page.getByRole('heading', { name: 'Uninstall', exact: true }) });
	const permanent = uninstall.getByRole('switch', { name: 'Permanently clear plugin data' });
	const confirmUninstall = uninstall.getByRole('button', { name: 'Confirm', exact: true });
	await expect(permanent).toBeChecked();
	await uninstall.getByText('Permanently clear plugin data', { exact: true }).click();
	await expect(permanent).not.toBeChecked();
	await uninstall.getByRole('button', { name: 'Cancel', exact: true }).click();
	await expect(uninstall).toHaveCount(0);
	await expect(fixtureView).toBeVisible();
	await fixtureView.getByRole('button', { name: 'Uninstall', exact: true }).click();
	await expect(permanent).toBeChecked();
	await permanent.click();
	await expect(permanent).not.toBeChecked();
	await confirmUninstall.click();
	await expect(uninstall).toHaveCount(0);
	await expect(card).toHaveCount(0);
	const retained = market.getByText(id, { exact: true });
	await expect(retained).toBeVisible();
	await market.getByRole('button', { name: 'Clear data', exact: true }).click();
	const clear = page.getByRole('dialog', { name: 'Clear data', exact: true });
	await clear.getByRole('button', { name: 'Cancel', exact: true }).click();
	await expect(clear).toHaveCount(0);
	await expect(retained).toBeVisible();
	await market.getByRole('button', { name: 'Clear data', exact: true }).click();
	await clear.getByRole('contentinfo').getByRole('button', { name: 'Clear data', exact: true }).click();
	await expect(clear).toHaveCount(0);
	await expect(retained).toHaveCount(0);

	await expect(supportCard).toHaveAttribute('data-status', 'available');
	await expect(supportCard.getByRole('status')).toHaveCount(0);
	await manageSupport.click();
	await supportDetails.getByRole('button', { name: 'Uninstall', exact: true }).click();
	await expect(permanent).toBeChecked();
	await confirmUninstall.click();
	await expect(uninstall).toHaveCount(0);
	await expect(manageSupport).toHaveCount(0);
});

test('键盘调整动画速度或拖回原值后释放预览，接受别页写入和失败回读', async ({ page }) => {
	const directory = await mkdtemp(join(tmpdir(), 'nexus-settings-speed-'));
	const app = new GoHost(join(directory, 'data'));
	const other = await page.context().newPage();
	let server: Awaited<ReturnType<typeof preview>> | undefined;
	try {
		server = await serveFrontend(app);
		const origin = frontendOrigin(server);
		await page.goto(origin);
		await page.getByRole('textbox', { name: 'Username' }).fill('owner');
		await page.getByLabel('Password', { exact: true }).fill('settings-speed-fixture');
		await page.getByRole('button', { name: 'Create account', exact: true }).click();
		await expect(page.getByRole('button', { name: 'Settings', exact: true })).toBeVisible();
		await other.goto(origin);
		for (const tab of [page, other]) {
			await tab.emulateMedia({ reducedMotion: 'no-preference' });
			await tab.getByRole('button', { name: 'Settings', exact: true }).click();
			await tab.getByRole('button', { name: 'Windows & controls', exact: true }).click();
		}
		const speed = page.getByRole('slider', { name: 'Animation speed' });
		const peer = other.getByRole('slider', { name: 'Animation speed' });
		await speed.press('ArrowRight');
		await expect(peer).toHaveAttribute('aria-valuenow', '1.3');
		await peer.press('Home');
		await expect(speed).toHaveAttribute('aria-valuenow', '0.5');
		await expect(page.locator('html')).toHaveCSS('--ui-motion-speed', '0.5');

		// 拖动中只预览；回到起点松手时滑块可能不会派发提交事件。
		await speed.hover();
		const thumb = (await speed.boundingBox())!;
		const x = thumb.x + thumb.width / 2;
		const y = thumb.y + thumb.height / 2;
		await page.mouse.down();
		try {
			await page.mouse.move(x + 1, y);
			await page.mouse.move(x + 48, y);
			await expect(speed).not.toHaveAttribute('aria-valuenow', '0.5');
			await expect(peer).toHaveAttribute('aria-valuenow', '0.5');
			await page.mouse.move(x - thumb.width, y);
			await expect(speed).toHaveAttribute('aria-valuenow', '0.5');
		} finally {
			await page.mouse.up();
		}
		await peer.press('ArrowRight');
		await expect(speed).toHaveAttribute('aria-valuenow', '0.6');

		// 拒绝下一笔修改，回读仍走实际宿主；不能让短暂预览压住已确认值。
		const checked = page.waitForResponse(
			(response) => response.url().endsWith(settingsBase) && response.request().method() === 'GET',
		);
		await page.route('**' + settingsBase, (route) =>
			route.request().method() === 'PATCH' ? route.fulfill({ status: 503 }) : route.continue(),
		);
		await speed.press('End');
		expect(SettingsSnapshotSchema.parse(await (await checked).json()).preferences.animationSpeed).toBe(0.6);
		await expect(speed).toHaveAttribute('aria-valuenow', '0.6');
		await expect(page.locator('html')).toHaveCSS('--ui-motion-speed', '0.6');
	} finally {
		await Promise.all([page.close(), other.close()]);
		try {
			await Promise.all([server?.close(), app.close()]);
		} finally {
			await rm(directory, { recursive: true, force: true });
		}
	}
});

for (const compact of [false, true]) {
	test(
		'同档双页新增不会相互覆盖，冲突移动保留已保存的位置：' + (compact ? '小屏' : '宽屏'),
		async ({ page, context }) => {
			const directory = await mkdtemp(join(tmpdir(), 'nexus-concurrent-desktop-'));
			const app = new GoHost(join(directory, 'data'));
			const other = await context.newPage();
			let server: Awaited<ReturnType<typeof preview>> | undefined;
			try {
				server = await serveFrontend(app);
				const origin = frontendOrigin(server);
				const tabs = [page, other];
				for (const tab of tabs) {
					await tab.emulateMedia({ reducedMotion: 'reduce' });
					await tab.setViewportSize({ width: compact ? 390 : 1440, height: 844 });
					await tab.goto(origin);
					if (tab === page) {
						await tab.getByRole('textbox', { name: 'Username' }).fill('owner');
						await tab.getByLabel('Password', { exact: true }).fill('desktop-fixture-password');
						await tab.getByRole('button', { name: 'Create account' }).click();
					}
					await expect(tab.getByRole('button', { name: 'Settings', exact: true })).toBeVisible();
					await tab.locator('.dock-reveal').evaluate((button: HTMLElement) => button.click());
					await tab.getByRole('button', { name: 'Edit desktop', exact: true }).click();
				}

				const read = async (): Promise<DesktopProfile | undefined> =>
					DesktopLayoutSnapshotSchema.parse(
						await (await page.request.get(origin + settingsLayoutPath)).json(),
					).layout?.[compact ? 'compact' : 'wide'];

				const status = async () => (await read())?.pages.map((p) => p.id);

				await expect.poll(status).toEqual(['home']);
				await Promise.all(
					tabs.map((tab) => tab.getByRole('button', { name: 'Add page', exact: true }).click()),
				);
				await expect.poll(status).toHaveLength(3);
				const ids = await status();
				expect(new Set(ids).size).toBe(3);
				for (const tab of tabs) {
					await tab.getByRole('button', { name: 'Page 1', exact: true }).click();
					await expect(tab.getByRole('status', { name: 'Page 1 of 3' })).toBeAttached();
				}
				await page.getByRole('button', { name: 'Move Settings', exact: true }).press('PageDown');
				await expect(page.getByRole('status', { name: 'Page 2 of 3' })).toBeAttached();
				await expect
					.poll(async () => (await read())?.pages[1]?.tiles.map((tile) => tile.key))
					.toContain('builtin:@nexus-terminal/settings');
				const saved = await read();
				await other.getByRole('button', { name: 'Move Settings', exact: true }).press('ArrowDown');
				await expect(
					other.locator('[data-ui="toast"]').filter({ hasText: 'The desktop layout changed elsewhere.' }),
				).toBeVisible();
				await other.reload();
				await expect(other.getByRole('status', { name: 'Page 2 of 3' })).toBeAttached();
				await expect(other.getByRole('button', { name: 'Settings', exact: true })).toBeVisible();
				expect(await read()).toEqual(saved);
			} finally {
				await Promise.all([page.close(), other.close()]);
				try {
					await Promise.all([server?.close(), app.close()]);
				} finally {
					await rm(directory, { recursive: true, force: true });
				}
			}
		},
	);
}

test('不同浏览器实时同步桌面风格和工具栏，桌面布局只在重新加载时读取', async ({ page, browser }) => {
	const directory = await mkdtemp(join(tmpdir(), 'nexus-desktop-sync-'));
	const app = new GoHost(join(directory, 'data'));
	const peer = await browser.newContext({ locale: 'en-US' });
	let server: Awaited<ReturnType<typeof preview>> | undefined;
	try {
		server = await serveFrontend(app);
		const origin = frontendOrigin(server);
		const other = await peer.newPage();
		for (const tab of [page, other]) {
			await tab.emulateMedia({ reducedMotion: 'reduce' });
			await tab.setViewportSize({ width: 1440, height: 900 });
			await tab.goto(origin);
			await tab.getByRole('textbox', { name: 'Username' }).fill('owner');
			await tab.getByLabel('Password', { exact: true }).fill('desktop-sync-fixture');
			await tab.getByRole('button', { name: tab === page ? 'Create account' : 'Sign in', exact: true }).click();
			await expect(tab.getByRole('button', { name: 'Settings', exact: true })).toBeVisible();
		}
		await page.getByRole('button', { name: 'Settings', exact: true }).click();
		await page.getByRole('button', { name: 'Resize Settings', exact: true }).press('Shift+ArrowRight');
		await expect
			.poll(() => page.evaluate(() => localStorage.getItem('nexus.windows.bounds')))
			.toContain('builtin:@nexus-terminal/settings');
		await page.getByRole('button', { name: /Liquid Glass/u }).click();
		await expect(other.locator('html')).toHaveAttribute('data-ui-desktop-style', 'glass');
		await page.getByRole('button', { name: 'Close application', exact: true }).click();
		const logs = page.getByRole('button', { name: 'Logs', exact: true });
		await logs.click({ button: 'right' });
		await page.getByRole('menuitem', { name: 'Pin to dock', exact: true }).click();
		await expect(other.locator('.dock-app')).toHaveCount(1);
		await page.locator('.dock-reveal').evaluate((el: HTMLElement) => el.click());
		await page.getByRole('button', { name: 'Edit desktop', exact: true }).click();
		await page.getByRole('button', { name: 'Add page', exact: true }).click();
		await expect
			.poll(
				async () =>
					DesktopLayoutSnapshotSchema.parse(
						await (await page.request.get(origin + settingsLayoutPath)).json(),
					).layout?.wide.pages.length,
			)
			.toBe(2);
		await expect(other.getByRole('status', { name: 'Page 1 of 1' })).toBeAttached();
		expect(await other.evaluate(() => localStorage.getItem('nexus.windows.bounds'))).toBeNull();
		await other.reload();
		await expect(other.getByRole('status', { name: 'Page 2 of 2' })).toBeAttached();
		await expect(other.locator('html')).toHaveAttribute('data-ui-desktop-style', 'glass');
		await expect(other.locator('.dock-app')).toHaveCount(1);
		await other.getByRole('button', { name: 'Page 1', exact: true }).click();
		await other.getByRole('button', { name: 'Logs', exact: true }).click({ button: 'right' });
		await other.getByRole('menuitem', { name: 'Unpin from dock', exact: true }).click();
		await expect(page.locator('.dock-app')).toHaveCount(0);
		expect(
			await page.evaluate(() =>
				Object.keys(localStorage).filter((key) => /^nexus\.desktop\.(style|pins|pages)$/u.test(key)),
			),
		).toEqual([]);
	} finally {
		await Promise.all([page.close(), peer.close()]);
		try {
			await Promise.all([server?.close(), app.close()]);
		} finally {
			await rm(directory, { recursive: true, force: true });
		}
	}
});
