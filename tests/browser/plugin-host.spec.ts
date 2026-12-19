import { randomUUID } from 'node:crypto';
import type { Locator, Page } from '@playwright/test';
import { version as hostVersion } from '../../package.json' with { type: 'json' };
import { LayoutProfileSchema } from '../../frontend/platform/viewport/viewport-api.js';
import { marketplaceFrontendBase } from '../../frontend/app/marketplace/marketplace-http-types.js';
import type { MarketplaceInstallPlan } from '../../frontend/app/marketplace/marketplace-install-types.js';
import {
	MarketplacePluginId,
	type MarketplaceOperation,
	type MarketplacePlugin,
} from '../../frontend/app/marketplace/marketplace-types.js';
import type { PluginRuntimeInfo } from '../../frontend/plugin/runtime/plugin-state-types.js';
import { settingsBase } from '../../frontend/app/settings/settings-http-types.js';
import { defaultSettings } from '../../frontend/app/settings/settings-types.js';
import fixtureManifest from '../fixtures/plugins/test/package.json' with { type: 'json' };
import { testPluginEntry } from './frontend-fixture.js';
import { expect, test } from './plugin-host-fixture.js';

// 设置窗口和内部滚动区使用同一个本地化名称；窗口操作只匹配外层。
const settingsWindow = (page: Page, includeHidden = false) =>
	page.getByRole('region', { name: 'Settings', exact: true, includeHidden }).and(page.locator('[data-window-id]'));

const desktopEntry = (url: URL) => /^\/assets\/AppDesktop-[\w-]+\.js$/u.test(url.pathname);

for (const entryFails of [false, true]) {
	test(`桌面等待首批插件入口完成（入口失败：${entryFails}）`, async ({ page, host: _host }) => {
		const release = Promise.withResolvers<void>();
		let requested = false;
		await page.route('**' + marketplaceFrontendBase + '/*/*/index.js', async (route) => {
			requested = true;
			await release.promise;
			if (entryFails) await route.fulfill({ status: 503 });
			else await route.fallback();
		});

		await page.goto('/');
		const loading = page.getByRole('status', { name: 'Preparing your workspace' });
		const desktop = page.locator('.desktop-shell');
		try {
			await expect(loading).toBeVisible();
			await expect.poll(() => requested).toBe(true);
			await expect(desktop).toHaveCount(0);
		} finally {
			release.resolve();
		}

		await expect(loading).toHaveCount(0);
		await expect(desktop.getByRole('button', { name: 'Plugin Marketplace', exact: true })).toBeVisible();
		await expect(desktop.getByRole('button', { name: 'Counter', exact: true })).toHaveCount(entryFails ? 0 : 1);
	});
}

test('插件入口短暂不可用后在原页面恢复', async ({ page, host: _host }) => {
	let attempts = 0;
	await page.route('**' + marketplaceFrontendBase + '/*/*/index.js', (route) => {
		if (++attempts === 1) return route.fulfill({ status: 503 });
		return route.fallback();
	});

	await page.goto('/');
	await page.getByRole('button', { name: 'Counter', exact: true }).click();
	await expect(page.getByRole('region', { name: 'Counter', exact: true })).toBeVisible();
	expect(attempts).toBe(2);
});

test('重新收到已安装清单时恢复加载失败的插件入口', async ({ page, host }) => {
	let available = false;
	await page.route('**' + marketplaceFrontendBase + '/*/*/index.js', (route) =>
		available ? route.fallback() : route.fulfill({ status: 503 }),
	);

	await page.goto('/');
	const desktop = page.locator('.desktop-shell');
	await expect(desktop).toBeVisible();
	const launcher = desktop.getByRole('button', { name: 'Counter', exact: true });
	await expect(launcher).toHaveCount(0);

	available = true;
	host.setPluginVersion(fixtureManifest.version);
	await launcher.click();
	await expect(page.getByRole('region', { name: 'Counter', exact: true })).toBeVisible();
});

for (const firstReadFailed of [false, true]) {
	test(`登录页沿用首次会话读取并继续轮询（首次读取失败：${firstReadFailed}）`, async ({ page }) => {
		const releasePrelogin = Promise.withResolvers<void>();
		const releasePoll = Promise.withResolvers<void>();
		const initialReads = firstReadFailed ? 2 : 1;
		let reads = 0;
		let preloginReads = 0;
		await page.route('**/api/auth/state', async (route) => {
			if (++reads === 1 && firstReadFailed)
				return route.fulfill({
					status: 503,
					json: { type: 'about:blank', status: 503, code: 'AUTH_REQUEST_FAILED' },
				});
			if (reads === initialReads + 1) await releasePoll.promise;
			return route.fulfill({ json: { initialized: true, account: null, methods: [] } });
		});
		await page.route('**/api/marketplace/frontends/prelogin', async (route) => {
			if (++preloginReads === 1) await releasePrelogin.promise;
			return route.fulfill({ json: { items: [] } });
		});

		try {
			await page.goto('/');
			if (firstReadFailed) {
				await expect(page.getByRole('status', { name: 'Preparing your workspace' })).toBeVisible();
				await expect(page.getByRole('button', { name: 'Sign in', exact: true })).toHaveCount(0);
				expect(preloginReads).toBe(0);
			}

			await expect(page.getByRole('button', { name: 'Sign in', exact: true })).toBeVisible({ timeout: 8000 });
			await expect.poll(() => preloginReads).toBe(1);
			expect(reads).toBe(initialReads);
			releasePrelogin.resolve();
			await expect.poll(() => reads, { timeout: 8000 }).toBe(initialReads + 1);
			await expect.poll(() => preloginReads).toBe(2);
		} finally {
			releasePrelogin.resolve();
			releasePoll.resolve();
		}
	});
}

for (const failsAgain of [false, true]) {
	test(`桌面资源读取失败后只自动重载一次（再次失败：${failsAgain}）`, async ({ page, host: _host }) => {
		let documents = 0;
		page.on('request', (request) => {
			if (request.isNavigationRequest() && new URL(request.url()).pathname === '/') documents++;
		});
		await page.route(desktopEntry, async (route) => {
			if (documents === 1 || failsAgain) await route.abort('internetdisconnected');
			else await route.continue();
		});
		await page.goto('/');
		if (failsAgain) {
			await expect(page.getByRole('button', { name: 'Reload page' })).toBeVisible();
			await expect(page.locator('.desktop-shell')).toHaveCount(0);
		} else {
			await expect(page.locator('.desktop-shell')).toBeVisible();
			await expect(page.getByRole('button', { name: 'Reload page' })).toHaveCount(0);
		}
		// A document can request the chunk for both module preload and import.
		expect(documents).toBe(2);
		await expect(page.getByRole('button', { name: 'Sign in', exact: true })).toHaveCount(0);
		await expect(page).toHaveURL(/\/$/u);
	});
}

const installedPluginsPath = `**/api/plugins/${encodeURIComponent(MarketplacePluginId)}/manager/plugins`;

test('OpenID Connect 的完整名称显示在 1×1 磁贴内', async ({ page, host: _host }) => {
	await page.emulateMedia({ reducedMotion: 'reduce' });
	const pluginId = fixtureManifest.name;
	await page.route(`**${marketplaceFrontendBase}/${encodeURIComponent(pluginId)}/*/index.js`, (route) =>
		route.fulfill({
			contentType: 'text/javascript',
			body: `export function activate(context) {
				context.contribute({ applications: [{ id: 'main', label: 'OpenID Connect', component: { render: () => null } }] });
				context.self.readiness.set({ state: 'ready' });
			}`,
		}),
	);
	const tile = page.locator(`[data-tile="${pluginId}:applications:main"]`);
	const launcher = tile.getByRole('button', { name: 'OpenID Connect', exact: true });
	const title = launcher.locator('[data-desktop-part="cover-title"]');
	for (const [width, height] of [
		[320, 568],
		[390, 844],
		[1366, 768],
	] as const) {
		await page.setViewportSize({ width, height });
		await page.goto('/');
		await expect(launcher).toHaveAttribute('data-single', 'true');
		await expect(title).toHaveText('OpenID Connect');
		await expect
			.poll(() =>
				launcher.evaluate((element) => {
					const name = element.querySelector('[data-desktop-part="cover-title"]')!;
					const icon = element.querySelector('[data-desktop-part="cover-icon"]')!.getBoundingClientRect();
					const bounds = element.getBoundingClientRect();
					return {
						textFits: name.scrollWidth <= name.clientWidth && name.scrollHeight <= name.clientHeight,
						contentFits: icon.top >= bounds.top && name.getBoundingClientRect().bottom <= bounds.bottom,
						iconSquare: Math.abs(icon.width - icon.height) < 1,
					};
				}),
			)
			.toEqual({ textFits: true, contentFits: true, iconSquare: true });
	}
});

test('再次进入时会话确认后先显示桌面，插件就绪后在原位打开', async ({ page, host: _host }) => {
	await page.setViewportSize({ width: 1440, height: 900 });
	await page.emulateMedia({ reducedMotion: 'reduce' });
	const { name: pluginId, version } = fixtureManifest;
	const releaseAuth = Promise.withResolvers<void>();
	const releaseInventory = Promise.withResolvers<void>();
	const releaseEntry = Promise.withResolvers<void>();
	let returning = false;
	await page.route('**/api/auth/state', async (route) => {
		if (returning) await releaseAuth.promise;
		await route.fallback();
	});
	await page.route(installedPluginsPath, async (route) => {
		if (returning) await releaseInventory.promise;
		await route.fulfill({
			json: {
				items: [
					{
						pluginId,
						version,
						kind: 'application',
						displayName: 'Counter Preview',
						hasBackend: false,
						dependsOn: {},
						icon: 'folder-open',
						source: { kind: 'local' },
						enabled: true,
						runtime: null,
						issue: null,
					},
				],
			},
		});
	});
	await page.route(`**${marketplaceFrontendBase}/${encodeURIComponent(pluginId)}/*/index.js`, async (route) => {
		if (returning) await releaseEntry.promise;
		await route.fallback();
	});
	await page.addInitScript(() => {
		window.addEventListener('nexus:test:lifecycle', (event) => {
			if ((event as CustomEvent).detail === 'activated')
				document.documentElement.dataset.counterActivated = 'true';
		});
	});
	const desktop = page.locator('.desktop-shell');
	const loading = page.getByRole('status', { name: 'Preparing your workspace' });
	const tile = desktop.locator(`[data-tile="${pluginId}:applications:counter"]`);
	const pendingLauncher = tile.getByRole('button', { name: 'Counter Preview', exact: true });
	const launcher = tile.getByRole('button', { name: 'Counter', exact: true });
	const counter = page.getByRole('region', { name: 'Counter', exact: true });
	try {
		await page.goto('/');
		await expect(launcher.locator('svg.lucide-folder-open')).toBeVisible();
		await expect.poll(() => page.evaluate(() => !!localStorage.getItem('nexus.desktop.preview'))).toBe(true);
		const position = await tile.boundingBox();
		returning = true;
		await page.reload({ waitUntil: 'commit' });
		await expect(loading).toBeVisible();
		await expect(desktop).toHaveCount(0);
		releaseAuth.resolve();
		await expect(loading).toHaveCount(0);
		await expect(pendingLauncher.locator('svg.lucide-folder-open')).toBeVisible();
		await expect(pendingLauncher).toHaveAttribute('aria-busy', 'true');
		await expect.poll(() => tile.boundingBox()).toEqual(position);
		await pendingLauncher.click();
		await expect(page.getByText('The plugin is not ready yet.', { exact: true })).toBeVisible();
		await expect(counter).toHaveCount(0);

		releaseEntry.resolve();
		await expect(page.locator('html')).toHaveAttribute('data-counter-activated', 'true');
		await pendingLauncher.click();
		await expect(counter).toHaveCount(0);

		releaseInventory.resolve();
		await expect(page.getByRole('region', { name: 'Counter Widget', exact: true })).toBeVisible();
		await expect(launcher).toBeVisible();
		await expect(launcher).not.toHaveAttribute('aria-busy');
		await launcher.click();
		await expect(counter).toBeVisible();
		await expect.poll(() => tile.boundingBox()).toEqual(position);
	} finally {
		releaseAuth.resolve();
		releaseEntry.resolve();
		releaseInventory.resolve();
	}
});

test('窗口按钮的全局提示响应悬停和键盘，并随操作关闭', async ({ page, host: _host }) => {
	await page.clock.install();
	await page.goto('/');
	await page.getByRole('button', { name: 'Settings', exact: true }).click();
	const settings = settingsWindow(page);
	const maximize = settings.getByRole('button', { name: 'Maximize', exact: true });
	const tooltip = page.getByRole('tooltip', { name: 'Maximize', exact: true });
	await expect(maximize).not.toHaveAttribute('title');
	await maximize.hover();
	await expect(tooltip).toBeVisible();
	const triggerBounds = (await maximize.boundingBox())!;
	const tooltipBounds = (await tooltip.boundingBox())!;
	const [upper, lower] =
		triggerBounds.y <= tooltipBounds.y ? [triggerBounds, tooltipBounds] : [tooltipBounds, triggerBounds];
	await page.mouse.move(
		(upper.x + upper.width / 2 + lower.x + lower.width / 2) / 2,
		(upper.y + upper.height + lower.y) / 2,
	);
	await page.clock.runFor(300);
	await expect(tooltip).toBeVisible();
	await page.mouse.move(tooltipBounds.x + tooltipBounds.width / 2, tooltipBounds.y + tooltipBounds.height / 2);
	await page.clock.runFor(300);
	await expect(tooltip).toBeVisible();
	await page.mouse.move(1, 1);
	await expect(tooltip).toHaveCount(0);

	await settings.getByRole('button', { name: 'Minimize', exact: true }).focus();
	await page.keyboard.press('Tab');
	await expect(maximize).toBeFocused();
	await expect(tooltip).toBeVisible();
	await page.keyboard.press('Escape');
	await expect(tooltip).toHaveCount(0);
	await expect(maximize).toBeFocused();
	await settings.evaluate((settingsWindow) => {
		const input = document.createElement('input');
		input.setAttribute('aria-label', 'Escape action');
		input.value = 'clear me';
		input.addEventListener('keydown', (event) => {
			if (event.key !== 'Escape') return;
			input.value = '';
			event.stopPropagation();
		});
		settingsWindow.querySelector('.application-window__body')!.append(input);
	});
	const input = settings.getByRole('textbox', { name: 'Escape action' });
	await input.focus();
	await maximize.hover();
	await expect(tooltip).toBeVisible();
	await input.press('Escape');
	await expect(input).toHaveValue('');
	await expect(tooltip).toHaveCount(0);
	await input.evaluate((element) => element.remove());
	await maximize.click();
	await expect(tooltip).toHaveCount(0);
	await expect(settings.getByRole('button', { name: 'Restore window', exact: true })).toBeVisible();
});

test('全局提示跨到相邻控件时保持可见且不拦截第一次点击', async ({ page, host: _host }) => {
	await page.setViewportSize({ width: 1440, height: 900 });
	await page.emulateMedia({ reducedMotion: 'reduce' });
	await page.goto('/');
	await page.getByRole('button', { name: 'Settings', exact: true }).click();
	const settings = settingsWindow(page);
	const windowOptions = settings.locator('[data-settings-module="window"]');
	const account = settings.locator('[data-settings-module="account"]');
	await expect(windowOptions).toHaveAttribute('aria-expanded', 'false');
	await expect(account).toHaveAttribute('aria-expanded', 'false');
	await windowOptions.hover();
	const tooltip = page.getByRole('tooltip');
	await expect(tooltip).toBeVisible();

	const bounds = (await account.boundingBox())!;
	const tip = (await tooltip.boundingBox())!;
	const point = { x: bounds.x + bounds.width / 2, y: bounds.y + bounds.height / 2 };
	// Keep the fixture honest: the first click targets a point inside the actual tooltip.
	expect(point.x).toBeGreaterThan(tip.x);
	expect(point.x).toBeLessThan(tip.x + tip.width);
	expect(point.y).toBeGreaterThan(tip.y);
	expect(point.y).toBeLessThan(tip.y + tip.height);
	await page.mouse.move(point.x, point.y, { steps: 6 });
	await expect(tooltip).toBeVisible();
	await page.mouse.click(point.x, point.y);
	await expect(account).toHaveAttribute('aria-expanded', 'true');
	await expect(tooltip).toHaveCount(0);
});

test('桌面侧栏在鼠标移入按钮提示时保持展开', async ({ page, host: _host }) => {
	await page.emulateMedia({ reducedMotion: 'reduce' });
	await page.goto('/');
	const dock = page.locator('.dock-region');
	const reveal = dock.getByRole('button', { name: 'Show toolbar', exact: true });
	await expect(reveal).toBeVisible();
	const handle = (await reveal.boundingBox())!;
	await page.mouse.move(handle.x + handle.width / 2, handle.y + handle.height / 2);
	await dock.getByRole('button', { name: 'Edit desktop', exact: true }).hover();
	const tooltip = page.getByRole('tooltip', { name: 'Edit desktop', exact: true });
	await expect(tooltip).toBeVisible();
	const bounds = (await tooltip.boundingBox())!;
	expect(bounds.y + 3).toBeLessThan((await dock.boundingBox())!.y);
	await page.mouse.move(bounds.x + bounds.width / 2, bounds.y + 3);
	await expect(dock).toHaveClass(/\bis-expanded\b/u);
	await expect(tooltip).toBeVisible();
	await page.mouse.move(200, 80);
	await expect(tooltip).toHaveCount(0);
	await expect(dock).not.toHaveClass(/\bis-expanded\b/u);
});

for (const keepLoginMethod of [true, false]) {
	test(`手机通行密钥登录等桌面就绪后一次切换（保留入口 ${keepLoginMethod}）`, async ({ page, host: _host }) => {
		await page.setViewportSize({ width: 390, height: 844 });
		const { name: pluginId, version } = fixtureManifest;
		const baseURL = `/api/auth/plugins/${encodeURIComponent(pluginId)}/passkey/`;
		const entryURL = `${marketplaceFrontendBase}/${encodeURIComponent(pluginId)}/${version}/index.js`;
		let signedIn = false;
		await page.route('**/api/auth/state', (route) =>
			route.fulfill({
				json: {
					initialized: true,
					account: signedIn ? { id: 'owner', username: 'test' } : null,
					methods:
						signedIn && !keepLoginMethod ? [] : [{ pluginId, id: 'passkey', label: 'Passkey', baseURL }],
				},
			}),
		);
		await page.route('**/api/marketplace/frontends/prelogin', (route) =>
			route.fulfill({
				json: { items: [{ pluginId, version, dependsOn: {}, entryURL, hasBackend: false, backend: null }] },
			}),
		);
		await page.route('**' + entryURL, (route) =>
			route.fulfill({
				contentType: 'text/javascript',
				body: `export function activate(context) {
				context.contribute({ login: [{ id: 'passkey', label: 'Passkey', async start(action) {
					await fetch(action.baseURL + 'verify', { method: 'POST', signal: action.signal });
					await action.onComplete();
				} }] });
				context.self.readiness.set({ state: 'ready' });
			}`,
			}),
		);
		await page.route('**' + baseURL + 'verify', (route) => {
			signedIn = true;
			return route.fulfill({ json: {} });
		});
		const release = Promise.withResolvers<void>();
		let pluginListRequested = false;
		await page.route(installedPluginsPath, async (route) => {
			pluginListRequested = true;
			await release.promise;
			await route.fallback();
		});

		const passkey = page.getByRole('button', { name: 'Passkey', exact: true });
		const pending = keepLoginMethod ? passkey : page.getByRole('button', { name: 'Sign in', exact: true });
		const startup = page.locator('.app-startup');
		const desktop = page.locator('.desktop-shell');
		try {
			await page.goto('/login');
			await expect(startup).toHaveCount(0);
			await passkey.click();
			await expect.poll(() => pluginListRequested).toBe(true);
			await expect(page).toHaveURL(/\/login$/u);
			await expect(pending).toHaveAttribute('aria-busy', 'true');
			await expect(page.getByLabel('Username', { exact: true })).toBeDisabled();
			await expect(startup).toHaveCount(0);
			await expect(desktop).toHaveCount(0);
		} finally {
			release.resolve();
		}

		await expect(desktop).toBeVisible();
		await expect(page).toHaveURL(/\/$/u);
		await expect(passkey).toHaveCount(0);
		await expect(startup).toHaveCount(0);
	});
}

test('账号密码登录在桌面就绪时应用账号外观和语言', async ({ page, host: _host }) => {
	await page.setViewportSize({ width: 390, height: 844 });
	await page.emulateMedia({ colorScheme: 'light' });
	const account = { id: 'owner', username: 'test' };
	let signedIn = false;
	await page.route('**/api/auth/state', (route) =>
		route.fulfill({ json: { initialized: true, account: signedIn ? account : null, methods: [] } }),
	);
	await page.route('**/api/auth/login', (route) => {
		signedIn = true;
		return route.fulfill({ json: account });
	});
	await page.route('**/api/marketplace/frontends/prelogin', (route) => route.fulfill({ json: { items: [] } }));
	await page.route('**' + settingsBase, (route) =>
		route.fulfill({ json: { revision: 2, preferences: { ...defaultSettings, locale: 'zh', theme: 'dark' } } }),
	);
	const release = Promise.withResolvers<void>();
	let pluginListRequested = false;
	await page.route(installedPluginsPath, async (route) => {
		pluginListRequested = true;
		await release.promise;
		await route.fallback();
	});

	const login = page.getByRole('button', { name: 'Sign in', exact: true });
	const html = page.locator('html');
	try {
		await page.goto('/login');
		await page.getByLabel('Username', { exact: true }).fill('test');
		await page.getByLabel('Password', { exact: true }).fill('fixture-password');
		const preferences = page.waitForResponse((response) => new URL(response.url()).pathname === settingsBase);
		await login.click();
		await (await preferences).finished();
		await expect.poll(() => pluginListRequested).toBe(true);
		await page.evaluate(
			() => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve))),
		);
		await expect(login).toHaveAttribute('aria-busy', 'true');
		await expect(html).toHaveAttribute('lang', 'en');
		await expect(html).toHaveAttribute('data-ui-mode', 'light');
		await expect(page.locator('.app-startup, .desktop-shell')).toHaveCount(0);
	} finally {
		release.resolve();
	}

	await expect(page.locator('.desktop-shell')).toBeVisible();
	await expect(html).toHaveAttribute('lang', 'zh');
	await expect(html).toHaveAttribute('data-ui-mode', 'dark');
	await expect(page).toHaveURL(/\/$/u);
});

async function dragDialog(page: Page, dialog: Locator, dx: number, dy: number) {
	const header = dialog.locator('[data-ui-part="dialog-header"]');
	await expect(header).toHaveCSS('cursor', 'grab');
	await dragFrom(page, header, dx, dy);
}

async function dragFrom(page: Page, handle: Locator, dx: number, dy: number) {
	const box = (await handle.boundingBox())!;
	const x = box.x + box.width / 2;
	const y = box.y + box.height / 2;
	await page.mouse.move(x, y);
	await page.mouse.down();
	await page.mouse.move(x + dx, y + dy, { steps: 5 });
	await page.mouse.up();
}

async function expectMarketplaceOperationLayout(dialog: Locator, buttonCount: number) {
	const layout = await dialog.evaluate((element) => {
		const target = element.querySelector('.marketplace-operation-target')!.getBoundingClientRect();
		const version = element.querySelector('.marketplace-operation-target__version')!.getBoundingClientRect();
		const buttons = [...element.querySelectorAll('footer button')].map((button) => button.getBoundingClientRect());
		return {
			versionOffset: version.y + version.height / 2 - target.y - target.height / 2,
			widths: buttons.map(({ width }) => width),
			leftInset: buttons[0]!.left - target.left,
			rightInset: buttons.at(-1)!.right - target.right,
		};
	});
	expect(layout.versionOffset).toBeCloseTo(0, 0);
	expect(layout.widths).toHaveLength(buttonCount);
	expect(Math.max(...layout.widths) - Math.min(...layout.widths)).toBeLessThan(1);
	expect(layout.leftInset).toBeCloseTo(0, 0);
	expect(layout.rightInset).toBeCloseTo(0, 0);
}

for (const failure of ['preview', 'submit', 'validate']) {
	test(`安装在 ${failure} 失败后重试不会自动降级另一个窗口已更新的纯前端插件`, async ({ page, host }) => {
		host.setPluginVersion(null);
		const repositoryId = randomUUID();
		const target = { kind: 'repository', repositoryId, pluginId: '@test/view', version: '1.0.0' };
		const view = {
			name: target.pluginId,
			displayName: 'Fixture View',
			version: target.version,
			type: 'module',
			peerDependencies: { 'nexus-terminal': '^' + hostVersion },
			nexus: { kind: 'application', entry: { frontend: 'view.js' } },
		};
		await page.route('**/api/plugins/*/plugins', (route) =>
			route.fulfill({
				json: {
					items: [{ id: target.pluginId, versions: [{ package: view, distributions: [], repositoryId }] }],
				},
			}),
		);
		let previews = 0;
		let submissions = 0;
		await page.route('**/api/plugins/*/manager/install-plan', (route) => {
			previews++;
			if (failure === 'preview' && previews === 1) return route.fulfill({ status: 503 });
			const previous =
				previews > 1
					? {
							source: { ...target, version: '1.1.0' },
							version: '1.1.0',
							enabled: true,
							revision: 'a'.repeat(64),
						}
					: undefined;
			const step = {
				package: view,
				source: target,
				action: previous ? 'update' : 'install',
				enabled: true,
				previous,
			};
			return route.fulfill({ json: { target, revision: 'b'.repeat(64), steps: [step], blockers: [] } });
		});
		await page.route('**/api/plugins/*/manager/install', (route) => {
			submissions++;
			if (failure !== 'validate') return route.fulfill({ status: 503 });
			return route.fulfill({
				status: 202,
				json: {
					id: randomUUID(),
					observationId: route.request().postDataJSON().observationId,
					change: { action: 'install', pluginId: target.pluginId, target, revision: 'b'.repeat(64) },
					state: 'failed',
					step: { phase: 'validate', pluginId: target.pluginId },
					error: 'MARKETPLACE_INSTALL_PLAN_CHANGED',
					createdAt: new Date().toISOString(),
					committed: false,
				},
			});
		});
		await page.goto('/');
		await page.getByRole('button', { name: 'Plugin Marketplace', exact: true }).click();
		await page.getByRole('button', { name: 'View Fixture View', exact: true }).click();
		const details = page.getByRole('dialog', { name: 'Plugin details' });
		await details.getByRole('button', { name: 'Install', exact: true }).click();
		const dialog = page.getByRole('dialog', { name: 'Plugin installation' });
		await dialog.getByRole('button', { name: 'Retry installation', exact: true }).click();
		await expect(dialog).toHaveCount(0);
		expect(previews).toBe(2);
		expect(submissions).toBe(failure === 'preview' ? 0 : 1);
	});
}

test('纯前端插件引入原生依赖时，窄屏也须明确确认后才会提交', async ({ page, host }) => {
	host.setPluginVersion(null);
	const repositoryId = randomUUID();
	const version = '1.0.0';
	const target = { kind: 'repository', repositoryId, pluginId: '@test/view', version };
	const dependency = { ...target, pluginId: '@test/native' };
	const manifest = { version, type: 'module', peerDependencies: { 'nexus-terminal': '^' + hostVersion } };
	const view = {
		...manifest,
		name: target.pluginId,
		displayName: 'Fixture View',
		nexus: { kind: 'application', entry: { frontend: 'view.js' }, dependsOn: { [dependency.pluginId]: version } },
	};
	const native = {
		...manifest,
		name: dependency.pluginId,
		nexus: { kind: 'extension', entry: { backend: 'native/backend.so' } },
	};
	const distribution = {
		tarball: 'https://native.example/plugin.tgz',
		platform: { os: 'linux', arch: 'arm64', libc: 'glibc', abi: '1' },
		integrity: 'sha256-' + Buffer.alloc(32).toString('base64'),
	};
	await page.route('**/api/plugins/*/plugins', (route) =>
		route.fulfill({
			json: { items: [{ id: target.pluginId, versions: [{ package: view, distributions: [], repositoryId }] }] },
		}),
	);
	await page.route('**/api/plugins/*/manager/install-plan', (route) =>
		route.fulfill({
			json: {
				target,
				revision: 'b'.repeat(64),
				steps: [
					{ package: native, source: dependency, distribution, action: 'install', enabled: true },
					{ package: view, source: target, action: 'install', enabled: true },
				],
				blockers: [],
			},
		}),
	);
	let submissions = 0;
	await page.route('**/api/plugins/*/manager/install', (route) => {
		submissions++;
		return route.fulfill({ status: 503 });
	});
	await page.setViewportSize({ width: 320, height: 740 });
	await page.goto('/');
	await page.getByRole('button', { name: 'Plugin Marketplace', exact: true }).click();
	const card = page.getByRole('button', { name: 'View Fixture View', exact: true });
	const details = page.getByRole('dialog', { name: 'Plugin details' });
	const preview = page.getByRole('dialog', { name: 'Plugin installation' });
	for (const cancel of [true, false]) {
		await card.click();
		await details.getByRole('button', { name: 'Install', exact: true }).click();
		await expect(preview.getByRole('alert')).toContainText(dependency.pluginId);
		const confirm = preview.getByRole('button', { name: 'Confirm install', exact: true });
		await expect(confirm).toBeInViewport({ ratio: 1 });
		expect(await confirm.evaluate((element) => element.scrollWidth <= element.clientWidth)).toBe(true);
		expect(submissions).toBe(0);
		if (cancel) {
			await preview.getByRole('button', { name: 'Cancel', exact: true }).click();
			await expect(preview).toHaveCount(0);
		} else await confirm.click();
	}
	await expect.poll(() => submissions).toBe(1);
});

test('联动更新先预览版本变更，确认后提交目标和计划摘要，遇到阻塞或受理失败可重试', async ({ page, host }) => {
	host.setPluginVersion(null);
	const repository = { id: randomUUID(), url: 'https://example.com/catalog.json', label: 'Official', official: true };
	const entries = [
		{ id: '@example/transport', name: 'Transport', old: '1.2.3', next: '2.0.0' },
		{ id: '@example/workspace', name: 'Workspace', old: '1.5.0', next: '2.1.0' },
		{ id: '@example/shared', name: 'Shared', old: '1.0.0', next: '1.0.0' },
		{ id: '@example/consumer', name: 'Consumer', old: '0.8.0', next: '1.0.0' },
	];
	const steps = entries.map(({ id, name, old, next }) => {
		const source = { kind: 'repository', repositoryId: repository.id, pluginId: id, version: next } as const;
		return {
			package: {
				name: id,
				displayName: name,
				version: next,
				type: 'module',
				peerDependencies: { 'nexus-terminal': '^' + hostVersion },
				nexus: {
					kind: 'application',
					entry:
						id === entries[0].id
							? { backend: 'native/backend.so', frontend: 'dist/browser/index.js' }
							: { frontend: 'index.js' },
				},
			},
			source,
			repository,
			action: old === next ? 'reuse' : 'update',
			enabled: true,
			...(id === entries[0].id && {
				distribution: {
					tarball: 'https://native.example/transport.tgz',
					platform: { os: 'linux', arch: 'arm64', libc: 'glibc', abi: '1' },
					integrity: 'sha256-' + Buffer.alloc(32).toString('base64'),
				},
			}),
			previous: { source: { ...source, version: old }, version: old, enabled: true, revision: 'a'.repeat(64) },
		} satisfies MarketplaceInstallPlan['steps'][number];
	});
	const target = steps[1]!.source;
	const plan: MarketplaceInstallPlan = {
		target,
		revision: 'b'.repeat(64),
		steps,
		blockers: [],
		affected: ['@example/monitor'],
	};
	await page.route('**/api/plugins/*/repositories', (route) => route.fulfill({ json: { items: [repository] } }));
	await page.route('**/api/plugins/*/repositories/*/refresh', (route) => route.fulfill({ status: 204 }));
	await page.route('**/api/plugins/*/plugins', (route) =>
		route.fulfill({
			json: {
				items: steps.map(({ package: manifest }) => ({
					id: manifest.name,
					versions: [{ repositoryId: repository.id, package: manifest, distributions: [] }],
				})),
			},
		}),
	);
	await page.route(installedPluginsPath, (route) =>
		route.fulfill({
			json: {
				items: steps.map(({ package: manifest, previous }) => ({
					pluginId: manifest.name,
					version: previous.version,
					displayName: manifest.displayName,
					kind: 'application',
					hasBackend: false,
					dependsOn: {},
					source: previous.source,
					enabled: true,
					runtime: null,
					issue: null,
				})),
			},
		}),
	);
	let blocked = true;
	await page.route('**/api/plugins/*/manager/install-plan', (route) => {
		expect(route.request().postDataJSON()).toEqual(target);
		const response = blocked
			? {
					target,
					revision: 'a'.repeat(64),
					steps: [],
					blockers: [
						{
							code: 'PLUGIN_DEPENDENCY_VERSION_MISMATCH',
							pluginId: entries[0]!.id,
							required: '^2.0.0',
							actual: entries[0]!.old,
							path: [entries[3]!.id, entries[0]!.id],
						},
					],
				}
			: plan;
		return route.fulfill({ json: response });
	});
	const confirmation = { target, revision: plan.revision };
	const submissions: (typeof confirmation)[] = [];
	await page.route('**/api/plugins/*/manager/install', (route) => {
		const { observationId, ...submitted } = route.request().postDataJSON();
		submissions.push(submitted);
		if (submissions.length === 1) return route.fulfill({ status: 503 });
		return route.fulfill({
			status: 202,
			json: {
				id: randomUUID(),
				observationId,
				change: { action: 'install', pluginId: target.pluginId, target, revision: 'b'.repeat(64) },
				state: 'succeeded',
				createdAt: new Date().toISOString(),
				committed: true,
				completedPackages: entries.filter(({ old, next }) => old !== next).map(({ id }) => id),
			},
		});
	});

	await page.goto('/');
	await page.getByRole('button', { name: 'Plugin Marketplace', exact: true }).click();
	await page.getByRole('button', { name: 'Manage installed plugins', exact: true }).click();
	await page.getByRole('button', { name: 'Update Workspace to 2.1.0', exact: true }).click();
	const preview = page.getByRole('region', { name: 'Workspace', exact: true });
	await expect(preview.getByText('v2.1.0', { exact: true })).toBeVisible();
	const retry = preview.getByRole('button', { name: 'Retry installation', exact: true });
	const confirm = preview.getByRole('button', { name: 'Update to 2.1.0', exact: true });
	await expect(preview.getByRole('heading', { name: 'Resolve dependencies', exact: true })).toBeVisible();
	await expect(preview.getByRole('alert')).toContainText('Dependency version mismatch');
	const blocker = preview.getByRole('listitem').filter({ hasText: '@example/transport' });
	await expect(blocker).toContainText('@example/transport');
	await expect(blocker).toContainText('Required version');
	await expect(blocker).toContainText('^2.0.0');
	await expect(blocker).toContainText('Actual version');
	await expect(blocker).toContainText('1.2.3');
	await blocker.getByText('Dependency path', { exact: true }).click();
	await expect(blocker).toContainText('@example/consumer');
	await expect(retry).toBeEnabled();
	expect(submissions).toHaveLength(0);

	for (const width of [1280, 390, 320]) {
		await page.setViewportSize({ width, height: 740 });
		await expect(retry).toBeInViewport({ ratio: 1 });
		expect(await blocker.evaluate((element) => element.scrollWidth <= element.clientWidth)).toBe(true);
	}
	blocked = false;
	await retry.click();
	const changes = preview.getByRole('table', { name: 'Version change', exact: true });
	await expect(preview.getByRole('alert')).toContainText('Only install plugins from sources you trust.');
	await expect(preview.getByRole('alert')).toContainText('@example/transport');
	await expect(preview.getByRole('alert')).toContainText('native.example');
	await expect(changes.locator('tbody tr th')).toHaveText(['Workspace', 'Transport', 'Consumer', 'Shared']);
	await expect(changes.getByRole('row').filter({ hasText: 'Shared' })).toContainText('Reuse');
	await expect(changes.getByText('1.5.0', { exact: true })).toBeVisible();
	expect(submissions).toHaveLength(0);
	await confirm.click();
	await expect.poll(() => submissions).toEqual([confirmation]);
	await expect(preview.getByText('Installation did not complete', { exact: true })).toBeVisible();
	await retry.click();
	await confirm.click();
	await expect.poll(() => submissions).toEqual([confirmation, confirmation]);
	await expect(preview.getByText('100%', { exact: true })).toBeVisible();
});

test('桌面首次渲染时市场卡片已有安装数量和正确尺寸', async ({ page, host: _host }) => {
	let requested = false;
	const release = Promise.withResolvers<void>();
	const releaseDesktop = Promise.withResolvers<void>();
	await page.route(installedPluginsPath, async (route) => {
		requested = true;
		await release.promise;
		await route.fallback();
	});
	await page.route(desktopEntry, async (route) => {
		await releaseDesktop.promise;
		await route.continue();
	});
	await page.addInitScript(() => {
		const layout = {
			pages: [
				{
					id: 'home',
					tiles: [{ key: 'builtin:marketplace', x: 0, y: 0, w: 2, h: 1 }],
				},
			],
			hidden: ['builtin:settings', 'builtin:log', 'builtin:backup'],
			current: 'home',
		};
		localStorage.setItem('nexus.desktop.pages', JSON.stringify({ compact: layout, medium: layout, wide: layout }));
		const observer = new MutationObserver(() => {
			const tile = document.querySelector('[data-tile="builtin:marketplace"] .marketplace-tile');
			if (!tile) return;
			observer.disconnect();
			document.documentElement.dataset.firstTileCount = tile.querySelector('strong')?.textContent;
			document.documentElement.dataset.firstTileHeight = String(tile.getBoundingClientRect().height);
		});
		observer.observe(document, { childList: true, subtree: true });
	});

	await page.goto('/');
	const loading = page.getByRole('status', { name: 'Preparing your workspace' });
	const desktop = page.locator('.desktop-shell');
	try {
		await expect.poll(() => requested).toBe(true);
		await expect(loading).toBeVisible();
		await expect(desktop).toHaveCount(0);
	} finally {
		releaseDesktop.resolve();
		release.resolve();
	}

	await expect(loading).toHaveCount(0);
	const tile = desktop.locator('.marketplace-tile');
	await expect(tile.locator('strong')).toHaveText('0');
	await expect(page.locator('html')).toHaveAttribute('data-first-tile-count', '0');
	const firstHeight = Number(await page.locator('html').getAttribute('data-first-tile-height'));
	const finalHeight = await tile.evaluate((element) => element.getBoundingClientRect().height);
	expect(firstHeight).toBeGreaterThan(0);
	expect(firstHeight).toBeCloseTo(finalHeight, 1);
});

test('插件数量读取超时后仍显示桌面', async ({ page, host: _host }) => {
	const release = Promise.withResolvers<void>();
	await page.route(installedPluginsPath, async (route) => {
		await release.promise;
		await route.fallback();
	});
	await page.addInitScript(() => {
		const layout = {
			pages: [
				{
					id: 'home',
					tiles: [{ key: 'builtin:marketplace', x: 0, y: 0, w: 2, h: 1 }],
				},
			],
			hidden: ['builtin:settings', 'builtin:log', 'builtin:backup'],
			current: 'home',
		};
		localStorage.setItem('nexus.desktop.pages', JSON.stringify({ compact: layout, medium: layout, wide: layout }));
	});
	try {
		await page.goto('/');
		const loading = page.getByRole('status', { name: 'Preparing your workspace' });
		await expect(loading).toBeVisible();
		await expect(loading).toHaveCount(0, { timeout: 10_000 });
		await expect(page.locator('.marketplace-tile strong')).toHaveText('—');
	} finally {
		release.resolve();
	}
});

test('市场封面的安装统计在方形、竖向和横向格位都不显示内框', async ({ page, host: _host }) => {
	await page.setViewportSize({ width: 1440, height: 900 });
	await page.addInitScript(() => {
		const [w, h] = new URLSearchParams(location.search).get('size')!.split('x').map(Number);
		const layout = {
			pages: [{ id: 'home', tiles: [{ key: 'builtin:marketplace', x: 0, y: 0, w, h }] }],
			hidden: ['builtin:settings', 'builtin:log', 'builtin:backup'],
			current: 'home',
		};
		localStorage.setItem('nexus.desktop.pages', JSON.stringify({ compact: layout, medium: layout, wide: layout }));
	});

	for (const size of ['2x2', '3x3', '1x4', '2x3', '3x2']) {
		await page.goto('/?size=' + size);
		const tile = page.locator('[data-tile="builtin:marketplace"]');
		const summary = tile.locator('[data-desktop-part="cover-summary"]');
		await expect(summary).toBeVisible();
		expect(
			await tile.evaluate((el) => ['gs-w', 'gs-h'].map((attr) => el.getAttribute(attr) || '1').join('x')),
		).toBe(size);
		await expect(summary.locator('strong')).toHaveText('0');
		await expect(summary).toHaveCSS('border-width', '0px');
		await expect(summary).toHaveCSS('background-color', 'rgba(0, 0, 0, 0)');
	}
});

test('设置封面在桌面和手机的竖向格位左对齐，摘要保持平铺', async ({ page, host: _host }) => {
	await page.addInitScript(() => {
		const [w, h] = new URLSearchParams(location.search).get('size')!.split('x').map(Number);
		const layout = {
			pages: [{ id: 'home', tiles: [{ key: 'builtin:settings', x: 0, y: 0, w, h }] }],
			hidden: ['builtin:marketplace', 'builtin:log', 'builtin:backup'],
			current: 'home',
		};
		localStorage.setItem('nexus.desktop.pages', JSON.stringify({ compact: layout, medium: layout, wide: layout }));
	});

	const tile = page.locator('[data-tile="builtin:settings"]');
	const identity = tile.locator('[data-desktop-part="cover-identity"]');
	const summary = tile.locator('[data-desktop-part="cover-summary"]');
	const art = tile.locator('[data-desktop-part="cover-art"]');
	for (const [width, height, sizes] of [
		[1440, 900, ['1x1', '1x2', '2x2', '2x3', '3x1']],
		[320, 640, ['1x2', '4x5']],
	] as const) {
		await page.setViewportSize({ width, height });
		for (const size of sizes) {
			await page.goto('/?size=' + size);
			await expect(tile.getByRole('button', { name: 'Settings', exact: true })).toBeVisible();
			await expect
				.poll(() =>
					tile.evaluate((el) => ['gs-w', 'gs-h'].map((attr) => el.getAttribute(attr) || '1').join('x')),
				)
				.toBe(size);
			if (size === '1x1') {
				await expect(summary).toHaveCount(0);
				await expect(identity).toHaveCSS('text-align', 'center');
			} else {
				await expect(summary).toBeVisible();
				await expect(summary).toHaveCSS('border-width', '0px');
				await expect(summary).toHaveCSS('background-color', 'rgba(0, 0, 0, 0)');
				await expect(art).toHaveCSS('border-width', size === '3x1' ? '1px' : '0px');
				if (size === '1x2') {
					await expect(identity).toHaveCSS('text-align', 'start');
					await expect(identity).toHaveCSS('flex-direction', width === 320 ? 'column' : 'row');
					const offset = await tile.evaluate((element) => {
						const icon = element.querySelector('[data-desktop-part="cover-icon"]')!.getBoundingClientRect();
						const field = element
							.querySelector('[data-desktop-part="cover-field"]')!
							.getBoundingClientRect();
						return field.left - icon.left;
					});
					expect(offset).toBeCloseTo(0, 1);
				}
			}
		}
	}
});

test('日志磁贴在 2×1、2×2、3×1 和 1×2 对齐统计，零值按日志等级着色', async ({ page, host: _host }) => {
	await page.emulateMedia({ reducedMotion: 'reduce', colorScheme: 'light' });
	await page.addInitScript(() => {
		const [w, h] = new URLSearchParams(location.search).get('size')!.split('x').map(Number);

		const layout = {
			pages: [
				{
					id: 'home',
					tiles: [
						{ key: 'builtin:log', x: 0, y: 0, w, h },
						{ key: 'builtin:marketplace', x: 0, y: h, w, h },
						{ key: 'builtin:backup', x: 0, y: 4, w: 1, h: 1 },
					],
				},
			],
			hidden: ['builtin:settings'],
			current: 'home',
		};
		localStorage.setItem('nexus.desktop.pages', JSON.stringify({ compact: layout, medium: layout, wide: layout }));
	});
	await page.route('**' + marketplaceFrontendBase + '/*/*/index.js', (route) =>
		route.fulfill({
			contentType: 'application/javascript',
			body: `
				export function activate(context) {
					const report = ({ detail }) => {
						for (let index = 0; index < detail; index++)
							context.app.log.report({ level: 'info', code: 'TEST_LOG_TILE_COUNT' });
						for (const level of ['info', 'warn', 'error', 'fatal'])
							context.app.log.report({ level, code: 'TEST_LOG_TILE_COUNT' });
					};
					window.addEventListener('nexus:test:log-sample', report);
					context.onDispose(() => window.removeEventListener('nexus:test:log-sample', report));
					context.self.readiness.set({ state: 'ready' });
				}
			`,
		}),
	);
	const tile = page.locator('[data-tile="builtin:log"]');
	const button = tile.getByRole('button', { name: 'Logs', exact: true });
	const summary = tile.locator('[data-desktop-part="cover-summary"]');
	const values = summary.locator('strong');

	const readoutLayout = () =>
		summary.evaluate((element) => {
			const cover = element.closest('.log-tile')!;
			const coverBounds = cover.getBoundingClientRect();
			const total = element.querySelector('.log-tile__total')!.getBoundingClientRect();
			const levels = [...element.querySelectorAll('.log-tile__metric')].map((row) => row.getBoundingClientRect());
			const horizontally =
				getComputedStyle(element.querySelector('.log-tile__summary')!).gridTemplateColumns.split(' ').length >
				1;
			const contained = [...element.querySelectorAll('.log-tile__label, strong')].every((box) => {
				const bounds = box.getBoundingClientRect();
				return (
					bounds.left >= coverBounds.left - 0.5 &&
					bounds.right <= coverBounds.right + 0.5 &&
					bounds.top >= coverBounds.top - 0.5 &&
					bounds.bottom <= coverBounds.bottom + 0.5
				);
			});
			return (
				contained &&
				levels[0]!.bottom <= levels[1]!.top + 0.5 &&
				(horizontally ? total.right <= levels[0]!.left + 0.5 : total.bottom <= levels[0]!.top + 0.5)
			);
		});

	for (const size of ['2x1', '2x2', '3x1', '1x2']) {
		await page.setViewportSize({ width: 1440, height: 900 });
		await page.goto('/?size=' + size);
		await expect(button).toBeVisible();
		await expect(values).toHaveText(['0', '0', '0']);
		await expect(values.nth(1)).toHaveCSS('color', 'rgb(135, 91, 33)');
		await expect(values.nth(2)).toHaveCSS('color', 'rgb(176, 62, 84)');
		for (const label of await summary.locator('.log-tile__metric .log-tile__label').all())
			await expect(label).toHaveCSS('color', 'rgb(17, 17, 17)');
		await page.evaluate(() => document.fonts.ready);

		for (const [width, height] of [
			[1440, 900],
			[390, 844],
			[720, 450],
			[320, 450],
			[320, 568],
		] as const) {
			await page.setViewportSize({ width, height });
			await expect(button).toHaveAttribute('data-size', size);
			await expect(summary).toBeVisible();
			await expect(values).toHaveText(['0', '0', '0']);
			await expect(summary).toHaveCSS('background-color', 'rgba(0, 0, 0, 0)');
			await expect.poll(readoutLayout).toBe(true);
		}
		await page.evaluate(() => window.dispatchEvent(new CustomEvent('nexus:test:log-sample', { detail: 496 })));
		await expect(values).toHaveText(['500', '1', '2']);
		for (const width of [320, 720]) {
			await page.setViewportSize({ width, height: 568 });
			await expect.poll(readoutLayout).toBe(true);
		}
		await button.click();
		const clear = page.getByRole('button', { name: 'Clear logs', exact: true });
		await expect(clear).toBeEnabled();
		await clear.click();
		await expect(values).toHaveText(['0', '0', '0']);
	}
});

test('首份插件清单超时后仍可打开内置应用', async ({ page, host: _host }) => {
	await page.emulateMedia({ reducedMotion: 'reduce' });
	await page.clock.install();
	await page.routeWebSocket('**/api/state/ws', () => {});
	await page.goto('/');

	const loading = page.getByRole('status', { name: 'Preparing your workspace' });
	const desktop = page.locator('.desktop-shell');
	await expect(loading).toBeVisible();
	await expect(desktop).toHaveCount(0);
	await page.clock.fastForward(15_000);
	await expect(loading).toHaveCount(0);
	await desktop.getByRole('button', { name: 'Settings', exact: true }).click();
	await expect(settingsWindow(page)).toBeVisible();
});

test('桌面空闲及指向入口时预加载窗口，点击复用并记录使用顺序', async ({ page, host: _host }) => {
	await page.addInitScript(() => {
		let next = 0;
		let loads = 0;
		const pending = new Map<number, IdleRequestCallback>();
		window.requestIdleCallback = (callback) => {
			pending.set(++next, callback);
			return next;
		};
		window.cancelIdleCallback = (id) => {
			pending.delete(id);
		};
		window.addEventListener('nexus:test:idle', () => {
			for (const [id, callback] of pending) {
				pending.delete(id);
				callback({
					didTimeout: false,

					timeRemaining: () => 20,
				});
			}
		});
		window.addEventListener('nexus:test:preloaded', () => {
			document.documentElement.dataset.preloads = String(++loads);
		});
	});
	await page.goto('/');
	const launcher = page.getByRole('button', { name: 'Counter', exact: true });
	const windowRegion = page.getByRole('region', { name: 'Counter', exact: true });
	const html = page.locator('html');
	await expect(launcher).toBeVisible();
	await expect(html).not.toHaveAttribute('data-preloads');
	await page.evaluate(() => window.dispatchEvent(new Event('nexus:test:idle')));
	await expect(html).toHaveAttribute('data-preloads', '1');
	await expect(windowRegion).toHaveCount(0);
	await launcher.click();
	await expect(windowRegion).toBeVisible();
	await expect(html).toHaveAttribute('data-preloads', '1');
	await expect
		.poll(() => page.evaluate(() => localStorage.getItem('nexus.desktop.recent-applications')))
		.toBe('["@nexus-terminal/test:applications:counter"]');

	await page.reload();
	await launcher.hover();
	await expect(html).toHaveAttribute('data-preloads', '1');
	await expect(windowRegion).toHaveCount(0);
});

test('桌面应用图标悬浮时保持原位且不越过卡片边界', async ({ page, host: _host }) => {
	for (const viewport of [
		{ width: 1440, height: 768 },
		{ width: 650, height: 550 },
	]) {
		await page.setViewportSize(viewport);
		await page.goto('/');
		const tile = page.getByRole('button', { name: 'Counter', exact: true });
		const icon = tile.locator('[data-desktop-part="cover-icon"]');
		await expect(icon).toBeVisible();
		await page.mouse.move(0, 0);
		const before = (await icon.boundingBox())!;
		await tile.hover();
		await expect(icon).toHaveCSS('filter', 'brightness(1.06)');
		await expect(icon).toHaveCSS('transform', 'none');
		const after = (await icon.boundingBox())!;
		const bounds = (await tile.boundingBox())!;
		expect(after.y).toBeCloseTo(before.y, 1);
		expect(after.y).toBeGreaterThanOrEqual(bounds.y - 0.1);
		expect(after.y + after.height).toBeLessThanOrEqual(bounds.y + bounds.height + 0.1);
	}
});

test('Vue 贡献随插件启停，关闭应用只清理当前视图', async ({ page, host }) => {
	const errors: string[] = [];
	page.on('pageerror', (error) => errors.push(error.message));
	await page.addInitScript(() => {
		document.documentElement?.setAttribute('data-lifecycle', '');
		window.addEventListener('nexus:test:lifecycle', (event) => {
			const root = document.documentElement;
			root.dataset.lifecycle = [root.dataset.lifecycle, (event as CustomEvent<string>).detail]
				.filter(Boolean)
				.join(',');
		});
	});
	await page.goto('/');
	const launcher = page.getByRole('button', { name: 'Counter', exact: true });
	const widget = page.getByRole('region', { name: 'Counter Widget' });
	await expect(launcher).toBeVisible();
	await expect(widget.getByText('Count: 0')).toBeVisible();
	await expect(page.getByRole('button', { name: 'Plugin Marketplace', exact: true })).toBeVisible();
	await expect(page.getByRole('button', { name: 'Backup and Restore', exact: true })).toBeVisible();
	await page.getByRole('button', { name: 'Settings', exact: true }).click();
	await page.getByRole('combobox', { name: 'Language' }).click();
	await page.getByRole('option', { name: '简体中文' }).click();
	await expect(page.locator('html')).toHaveAttribute('lang', 'zh');
	await page.getByRole('region', { name: '设置', exact: true }).getByRole('button', { name: '关闭应用' }).click();
	await expect(page.getByRole('region', { name: '设置', exact: true })).toHaveCount(0);
	await expect(widget.getByText('计数：0')).toBeVisible();
	const localizedLauncher = page.getByRole('button', { name: '计数器', exact: true });
	await expect(localizedLauncher).toBeVisible();
	await localizedLauncher.click();
	const application = page.getByRole('region', { name: '计数器', exact: true });
	await expect(application.locator('.application-window__identity svg.lucide-square-terminal')).toBeVisible();
	await page.locator('.dock-reveal').evaluate((button: HTMLElement) => button.click());
	const dockEntry = page.getByRole('button', { name: '切换到计数器', exact: true });
	await expect(dockEntry.locator('svg.lucide-square-terminal')).toBeVisible();
	await application.getByRole('button', { name: '加一' }).click();
	await expect(application.getByText('计数：1')).toBeVisible();
	await application.getByRole('button', { name: '最小化' }).click();
	await expect(application).toBeHidden();
	await localizedLauncher.click();
	await expect(application.getByText('计数：1')).toBeVisible();
	await application.getByRole('button', { name: '关闭应用' }).click();
	await expect(application).toHaveCount(0);
	await expect(widget.getByText('计数：0')).toBeVisible();
	await expect(page.locator('html')).toHaveAttribute('data-lifecycle', 'activated,view-disposed');

	host.setPluginVersion(null);
	await expect(widget).toHaveCount(0);
	await expect(localizedLauncher).toHaveCount(0);
	await expect(page.locator('html')).toHaveAttribute(
		'data-lifecycle',
		'activated,view-disposed,view-disposed,deactivated,plugin-disposed',
	);
	host.setPluginVersion('1.0.0');
	await expect(localizedLauncher).toBeVisible();
	await expect(widget.getByText('计数：0')).toBeVisible();
	host.setPluginVersion('1.0.1');
	await expect(page.locator('html')).toHaveAttribute(
		'data-lifecycle',
		'activated,view-disposed,view-disposed,deactivated,plugin-disposed,activated,view-disposed,deactivated,plugin-disposed,activated',
	);
	await expect(widget.getByText('计数：0')).toBeVisible();
	expect(errors).toEqual([]);
});

for (const { disabling, inventoryFirst } of [
	{ disabling: false, inventoryFirst: false },
	{ disabling: false, inventoryFirst: true },
	{ disabling: true, inventoryFirst: false },
	{ disabling: true, inventoryFirst: true },
]) {
	test(`${disabling ? '停用' : '卸载'}应用释放宽窄桌面格位（清单先到：${inventoryFirst}）`, async ({
		page,
		host,
	}) => {
		await page.setViewportSize({ width: 1280, height: 800 });
		const pluginId = '@nexus-terminal/test';
		const app = { key: `${pluginId}:applications:counter`, x: 2, y: 0, w: 2, h: 1 };
		const widget = { key: `${pluginId}:widgets:counter`, x: 2, y: 0, w: 2, h: 1 };
		const marketTile = { key: 'builtin:marketplace', x: 0, y: 0, w: 2, h: 1 };
		const layout = {
			wide: {
				current: 'home',
				hidden: [],
				pages: [
					{ id: 'home', tiles: [marketTile, app] },
					{ id: 'second', tiles: [widget] },
				],
			},
			medium: {
				current: 'home',
				hidden: [],
				pages: [
					{ id: 'home', tiles: [marketTile, app] },
					{ id: 'second', tiles: [widget] },
				],
			},
			compact: { current: 'home', hidden: [app.key], pages: [{ id: 'home', tiles: [marketTile, widget] }] },
		};
		const plugin = {
			pluginId,
			displayName: 'Counter',
			version: '1.0.0',
			kind: 'application',
			hasBackend: false,
			dependsOn: {},
			source: { kind: 'local' },
			enabled: true,
			runtime: null,
			issue: null,
		};
		const pins = [app.key, 'builtin:settings'];
		let items = [plugin];
		await page.route(installedPluginsPath, (route) => route.fulfill({ json: { items } }));
		await page.addInitScript(
			({ layout, pins }) => {
				if (localStorage.getItem('nexus.desktop.pages')) return;
				localStorage.setItem('nexus.desktop.pages', JSON.stringify(layout));
				localStorage.setItem('nexus.desktop.pins', JSON.stringify(pins));
			},
			{ layout, pins },
		);
		await page.goto('/');
		const launcher = page.getByRole('button', { name: 'Counter', exact: true });
		const pluginTiles = page.locator(`[data-tile^="${pluginId}:"]`);
		await expect(launcher).toBeVisible();
		await page.getByRole('button', { name: 'Plugin Marketplace', exact: true }).click();
		const market = page.getByRole('region', { name: 'Plugin Marketplace', exact: true });
		await market.getByRole('button', { name: 'Manage installed plugins', exact: true }).click();
		const managed = market.getByRole('button', { name: 'Manage Counter', exact: true });
		await expect(managed).toBeVisible();

		const savedLayout = () =>
			page.evaluate(() => JSON.parse(localStorage.getItem('nexus.desktop.pages')!) as typeof layout);

		const savedPins = () =>
			page.evaluate(() => JSON.parse(localStorage.getItem('nexus.desktop.pins')!) as string[]);

		const before = await savedLayout();

		if (!inventoryFirst) {
			host.setPluginVersion(null);
			await expect(pluginTiles.locator('.desktop-tile__placeholder')).toHaveCount(1);
			expect(await savedLayout()).toEqual(before);
		}
		items = disabling ? [{ ...plugin, enabled: false }] : [];
		host.setOperations([
			{
				id: randomUUID(),
				change: disabling
					? { action: 'set-enabled', pluginId, enabled: false, impactRevision: 'a'.repeat(64) }
					: { action: 'uninstall', pluginId, data: 'keep', revision: 'a'.repeat(64) },
				createdAt: new Date().toISOString(),
				committed: true,
				state: 'succeeded',
			},
		]);
		if (disabling)
			await expect(market.locator(`[data-marketplace-plugin="${pluginId}"] > article`)).toHaveAttribute(
				'data-status',
				'disabled',
			);
		else await expect(managed).toHaveCount(0);
		if (inventoryFirst) {
			await expect(
				pluginTiles.getByRole('button', { name: 'Counter', exact: true, includeHidden: true }),
			).toHaveCount(1);
			expect(await savedLayout()).toEqual(before);
			host.setPluginVersion(null);
		}
		await expect(pluginTiles).toHaveCount(0);
		for (const profile of LayoutProfileSchema.options) {
			const { current, hidden, pages } = before[profile];
			expect((await savedLayout())[profile]).toEqual({
				current,
				hidden: disabling ? hidden : hidden.filter((key) => key !== app.key),
				pages: pages.map((page) => ({
					...page,
					tiles: page.tiles.filter(({ key }) => key !== app.key && key !== widget.key),
				})),
			});
		}
		expect(await savedPins()).toEqual(disabling ? pins : ['builtin:settings']);
		await page.setViewportSize({ width: 390, height: 780 });
		if (disabling)
			await page.evaluate(
				(layout) => localStorage.setItem('nexus.desktop.pages', JSON.stringify(layout)),
				before,
			);
		await page.reload();
		await expect(page.locator('.desktop-shell')).toHaveAttribute('data-profile', 'compact');
		await expect(pluginTiles).toHaveCount(0);
		if (disabling) {
			items = [plugin];
			host.setPluginVersion(plugin.version);
			host.setOperations([
				{
					id: randomUUID(),
					change: { action: 'set-enabled', pluginId, enabled: true },
					createdAt: new Date().toISOString(),
					committed: true,
					state: 'succeeded',
				},
			]);
			await expect(page.getByRole('region', { name: 'Counter Widget' })).toBeVisible();
			await expect(launcher).toHaveCount(0);
			await page.setViewportSize({ width: 1280, height: 800 });
			await expect(launcher).toBeVisible();
			expect(await savedPins()).toEqual(pins);
		}
	});
}

test('必需依赖停用后统一暂停打开入口，原窗口可定位依赖并恢复', async ({ page, host }) => {
	await page.setViewportSize({ width: 1280, height: 800 });
	await page.emulateMedia({ reducedMotion: 'reduce' });
	const appId = '@nexus-terminal/test';
	const serviceId = '@example/service';
	const providerId = '@example/foundation';
	const otherProviders = [
		['@example/transport-provider', 'Long-distance desktop connection transport provider'],
		['@example/credentials', 'Credentials'],
		['@example/session', 'Session'],
		['@example/tunnel', 'Tunnel'],
	] as const;
	const version = '1.0.0';
	const installedDescription = 'An example application';
	const betaDescription = 'A different preview of the example application';
	const installed: readonly MarketplacePlugin[] = (
		[
			{
				pluginId: appId,
				displayName: 'Counter',
				description: installedDescription,
				kind: 'application',
				dependsOn: { [serviceId]: '^1.0.0', [providerId]: '^1.0.0' },
			},
			{
				pluginId: serviceId,
				displayName: 'Service',
				kind: 'extension',
				dependsOn: {
					[providerId]: '^1.0.0',
					...Object.fromEntries(otherProviders.map(([id]) => [id, '^1.0.0'])),
				},
			},
			{ pluginId: providerId, displayName: 'Foundation', kind: 'extension', dependsOn: {} },
			...otherProviders.map(([pluginId, displayName]) => ({
				pluginId,
				displayName,
				kind: 'extension' as const,
				dependsOn: {},
			})),
		] as const
	).map((item) => ({
		...item,
		version,
		hasBackend: false,
		source: { kind: 'local' },
		enabled: true,
		runtime: null,
		issue: null,
	}));
	let items = installed;
	await page.route(installedPluginsPath, (route) => route.fulfill({ json: { items } }));
	await page.route('**/api/plugins/*/plugins', (route) =>
		route.fulfill({
			json: {
				items: [
					{
						id: appId,
						versions: [
							{
								repositoryId: randomUUID(),
								package: {
									name: appId,
									description: betaDescription,
									version: '2.0.0-beta.1',
									type: 'module',
									peerDependencies: { 'nexus-terminal': '^' + hostVersion },
									nexus: { kind: 'application', entry: { frontend: 'index.js' } },
								},
								distributions: [],
							},
						],
					},
				],
			},
		}),
	);
	await page.route('**' + marketplaceFrontendBase + '/' + encodeURIComponent(appId) + '/*/index.js', (route) =>
		route.fulfill({
			contentType: 'text/javascript',
			body: `
				import { activate as start } from ${JSON.stringify(testPluginEntry)};
				export { deactivate } from ${JSON.stringify(testPluginEntry)};
				export function activate(context) {
					function open() {
						try { context.app.windows.open('counter'); }
						catch (error) { document.documentElement.dataset.openError = error.code; }
					}
					window.addEventListener('nexus:test:open', open, { signal: context.signal });
					start(context);
				}
			`,
		}),
	);
	const disable: MarketplaceOperation = {
		id: randomUUID(),
		createdAt: new Date().toISOString(),
		change: { action: 'set-enabled', pluginId: providerId, enabled: false, impactRevision: 'a'.repeat(64) },
		state: 'running',
		committed: true,
	};
	await page.route(`${installedPluginsPath}/${encodeURIComponent(providerId)}`, async (route) => {
		const { enabled, observationId } = route.request().postDataJSON();
		expect(enabled).toBe(true);
		items = installed;
		const operation: MarketplaceOperation = {
			id: randomUUID(),
			createdAt: new Date().toISOString(),
			observationId,
			change: { action: 'set-enabled', pluginId: providerId, enabled: true },
			state: 'succeeded',
			committed: true,
		};
		host.setOperations([operation]);
		await route.fulfill({ status: 202, json: operation });
	});
	await page.goto('/');
	const launcher = page.getByRole('button', { name: 'Counter', exact: true });
	await launcher.click({ button: 'right' });
	await page.getByRole('menuitem', { name: 'Pin to dock', exact: true }).click();
	await launcher.click();
	const counter = page.getByRole('region', { name: 'Counter', exact: true });
	const windowId = (await counter.getAttribute('data-window-id'))!;
	await counter.getByRole('button', { name: 'Increment', exact: true }).click();
	await expect(counter.getByText('Count: 1')).toBeVisible();

	items = installed.map((item) => (item.pluginId === providerId ? { ...item, enabled: false } : item));
	host.setOperations([disable]);
	await expect(counter.getByText('Foundation is disabled')).toBeVisible();
	await expect(counter).toHaveAttribute('data-window-id', windowId);
	await expect(counter.getByRole('button', { name: 'Increment', exact: true })).toHaveCount(0);
	await expect(page.locator(`[data-tile^="${appId}:"]`)).toHaveCount(0);
	await expect(page.getByRole('button', { name: 'Switch to Counter', includeHidden: true })).toHaveCount(0);
	host.setOperations([{ ...disable, state: 'succeeded' }]);

	await page.evaluate(() => window.dispatchEvent(new Event('nexus:test:open')));
	await expect(page.locator('html')).toHaveAttribute('data-open-error', 'PLUGIN_APPLICATION_UNAVAILABLE');
	const management = page.getByRole('dialog', { name: 'Manage installed plugin', exact: true });
	await expect(management.getByRole('heading', { name: 'Foundation', exact: true })).toBeVisible();
	await management.getByRole('button', { name: 'Close application', exact: true }).press('Enter');
	const market = page.getByRole('region', { name: 'Plugin Marketplace', exact: true });
	await market.getByRole('searchbox').fill('');
	const card = market.locator(`[data-marketplace-plugin="${appId}"] > article`);
	await expect(card).toHaveAttribute('data-status', 'blocked');
	await expect(card.getByText(installedDescription, { exact: true })).toBeVisible();
	await expect(card.getByText(betaDescription, { exact: true })).toHaveCount(0);
	await expect(card.getByRole('status')).toHaveCount(0);
	const recoverCard = card.getByRole('button', { name: 'Enable dependency for Counter', exact: true });
	await expect(recoverCard).toBeVisible();
	await card.getByRole('button', { name: 'Manage Counter', exact: true }).click();
	const dependencies = management.getByRole('table', { name: 'Blocked dependencies', exact: true });
	await expect(dependencies.getByRole('columnheader', { name: 'Package name' })).toBeVisible();
	await expect(dependencies.getByRole('rowheader')).toHaveText([providerId]);
	await expect(management.getByRole('switch', { name: 'Show on desktop', exact: true })).toBeDisabled();
	await dependencies.getByRole('button', { name: 'Enable', exact: true }).click();
	await expect(management.getByRole('heading', { name: 'Foundation', exact: true })).toBeVisible();
	await expect(management.getByRole('switch', { name: 'Enable plugin', exact: true })).not.toBeChecked();
	await management.getByRole('button', { name: 'Close application', exact: true }).press('Enter');
	await expect(market.getByRole('searchbox')).toHaveValue('');
	await expect(card.getByRole('button', { name: 'Manage Counter', exact: true })).toBeFocused();
	await market.getByRole('button', { name: 'Close application', exact: true }).press('Enter');

	await page.setViewportSize({ width: 390, height: 780 });
	await expect(page.locator('.desktop-shell')).toHaveAttribute('data-profile', 'compact');
	await expect(page.locator(`[data-tile^="${appId}:"]`)).toHaveCount(0);
	await counter.getByRole('button', { name: 'Enable', exact: true }).click();
	await expect(management.getByRole('heading', { name: 'Foundation', exact: true })).toBeVisible();
	const enable = management.getByRole('switch', { name: 'Enable plugin', exact: true });
	await expect(enable).not.toBeChecked();
	await management.getByRole('button', { name: 'Close application', exact: true }).press('Enter');
	await market.getByRole('searchbox').fill('Counter');
	const enableRequest = page.waitForRequest(
		(request) => request.method() === 'PATCH' && request.url().endsWith(encodeURIComponent(providerId)),
	);
	await recoverCard.click();
	expect((await enableRequest).postDataJSON()).toMatchObject({ enabled: true });
	await expect(management).toBeHidden();
	await expect(card.getByRole('button', { name: 'Open Counter', exact: true })).toBeVisible();
	await market.getByRole('button', { name: 'Close application', exact: true }).press('Enter');
	await expect(counter).toHaveAttribute('data-window-id', windowId);
	await expect(counter.getByText('Count: 0')).toBeVisible();
	await expect(page.locator(`[data-tile^="${appId}:"]`)).toHaveCount(2);
	await expect(page.locator('.dock-region')).toBeAttached();
	await counter.getByRole('button', { name: 'Minimize', exact: true }).click();
	await page.locator('.dock-reveal').evaluate((button: HTMLElement) => button.click());
	const task = page.getByRole('button', { name: 'Switch to Counter', exact: true });
	await expect(task).toBeVisible();
	await task.click();
	await expect(counter).toHaveAttribute('data-window-id', windowId);
	await expect(counter.getByText('Count: 0')).toBeVisible();

	items = installed.filter((item) => item.pluginId !== providerId);
	host.setOperations([
		{
			id: randomUUID(),
			createdAt: new Date().toISOString(),
			change: { action: 'uninstall', pluginId: providerId, data: 'keep', revision: 'a'.repeat(64) },
			state: 'succeeded',
			committed: true,
		},
	]);
	await expect(counter.getByText('@example/foundation is missing')).toBeVisible();
	await counter.getByRole('button', { name: 'Find plugin', exact: true }).click();
	await expect(market.getByRole('button', { name: 'Discover', exact: true })).toHaveAttribute('aria-pressed', 'true');
	await expect(market.getByRole('searchbox')).toHaveValue(providerId);
	await market.getByRole('button', { name: 'Manage installed plugins', exact: true }).click();
	await card.getByRole('button', { name: 'Find dependency for Counter', exact: true }).click();
	await expect(market.getByRole('button', { name: 'Discover', exact: true })).toHaveAttribute('aria-pressed', 'true');
	await expect(market.getByRole('searchbox')).toHaveValue(providerId);

	items = items.map((item) =>
		otherProviders.some(([id]) => id === item.pluginId) ? { ...item, enabled: false } : item,
	);
	host.setOperations(
		otherProviders.map(([pluginId]) => ({
			...disable,
			id: randomUUID(),
			change: { action: 'set-enabled', pluginId, enabled: false, impactRevision: 'a'.repeat(64) },
			state: 'succeeded',
		})),
	);
	await market.getByRole('button', { name: 'Manage installed plugins', exact: true }).click();
	await card.getByRole('button', { name: 'Resolve dependencies for Counter', exact: true }).click();
	await expect(dependencies.getByRole('rowheader')).toHaveText([providerId, ...otherProviders.map(([id]) => id)]);
	const scrollArea = dependencies.locator('xpath=ancestor::*[@data-ui-scroll-viewport][1]');
	await expect(scrollArea).toBeFocused();
	for (const width of [390, 320]) {
		await page.setViewportSize({ width, height: 780 });
		await expect.poll(() => scrollArea.evaluate((element) => element.scrollWidth - element.clientWidth)).toBe(0);
		await expect
			.poll(() => scrollArea.evaluate((element) => element.scrollHeight > element.clientHeight))
			.toBe(true);
		await expect(dependencies.getByRole('columnheader', { name: 'Status' })).toHaveCSS('text-align', 'center');
		await expect(dependencies.getByRole('columnheader', { name: 'Action' })).toHaveCSS('text-align', 'center');
		await expectMarketplaceOperationLayout(management, 1);
	}
	const lastDependency = dependencies.getByRole('row').filter({ hasText: '@example/tunnel' });
	await lastDependency.getByRole('button', { name: 'Enable', exact: true }).focus();
	await expect(lastDependency.getByRole('button', { name: 'Enable', exact: true })).toBeInViewport();
	await dependencies.getByRole('button', { name: 'Find plugin', exact: true }).click();
	await expect(management).toBeHidden();
	await expect(market.getByRole('searchbox')).toHaveValue(providerId);
});

test('插件 Toast 使用当前语言，停用后撤销该实例的提示', async ({ page, host }) => {
	const transitionWarnings: string[] = [];
	page.on('console', (message) => {
		const text = message.text();
		if (message.type() === 'warning' && text.includes('renders non-element root') && text.includes('ToastRoot'))
			transitionWarnings.push(text);
	});
	await page.goto('/?plugin-notices');
	const widget = page.getByRole('region', { name: 'Counter Widget' });
	await expect(widget.getByText('Count: 0')).toBeVisible();
	const animatedDurations = await page.evaluateHandle(() => {
		const durations: number[] = [];
		const animate = Element.prototype.animate;
		Element.prototype.animate = function (keyframes, options) {
			const animation = animate.call(this, keyframes, options);
			if (this.matches('[data-ui="toast"]')) durations.push(Number(animation.effect?.getTiming().duration));
			return animation;
		};
		return durations;
	});
	await page.getByRole('button', { name: 'Settings', exact: true }).click();
	const language = page.getByRole('combobox', { name: 'Language' });
	await expect(language).toBeVisible();

	const increment = () =>
		widget.getByRole('button', { name: 'Increment' }).evaluate((button: HTMLButtonElement) => button.click());

	await increment();
	const toast = page.locator('[data-ui="toast"]');
	await expect(toast.getByText('Saved 1 item(s).')).toBeVisible();
	expect(await animatedDurations.jsonValue()).toContain(320);

	const toastSize = () =>
		toast.evaluate(async (element) => {
			await Promise.allSettled(element.getAnimations().map((animation) => animation.finished));
			const body = element.querySelector('.ui-toast__message')!.getBoundingClientRect();
			return {
				textWidth: body.width,
				textHeight: body.height,
				cardHeight: element.getBoundingClientRect().height,
			};
		});

	const single = await toastSize();
	await increment();
	await expect(toast.getByText('Saved 2 item(s).', { exact: true })).toBeVisible();
	await expect(toast.getByText('1 of 2', { exact: true })).toHaveCSS('clip-path', 'inset(50%)');
	await expect(toast.getByText('1/2', { exact: true })).toHaveCount(0);
	const multiple = await toastSize();
	expect(await animatedDurations.jsonValue()).toContain(190);
	for (const key of ['textWidth', 'textHeight', 'cardHeight'] as const)
		expect(multiple[key]).toBeCloseTo(single[key], 2);
	const closeOffset = await toast.evaluate((element) => {
		const bounds = element.getBoundingClientRect();
		const close = element.querySelector('.ui-toast__close')!.getBoundingClientRect();
		return (close.top + close.bottom - bounds.top - bounds.bottom) / 2;
	});
	expect(closeOffset).toBeCloseTo(0, 1);
	await language.click();
	await page.getByRole('option', { name: '简体中文' }).click();
	await expect(toast.getByText('已保存 2 项。')).toBeVisible();

	await toast.focus();
	await page.keyboard.press('ArrowUp');
	await expect(toast.getByText('已保存 1 项。')).toBeVisible();
	await expect(toast).toBeFocused();
	expect(await animatedDurations.jsonValue()).toEqual(expect.arrayContaining([130, 200]));

	await page.emulateMedia({ reducedMotion: 'reduce' });
	await expect(page.locator('html')).toHaveAttribute('data-ui-motion', 'reduced');
	const beforeDismiss = await animatedDurations.jsonValue();
	await page.keyboard.press('Escape');
	await expect(toast.getByText('已保存 2 项。')).toBeVisible();
	await expect(toast).toBeFocused();
	expect(await animatedDurations.jsonValue()).toEqual(beforeDismiss);

	host.setPluginVersion(null);
	await expect(toast.getByText('已保存 2 项。')).toHaveCount(0);
	expect(transitionWarnings).toEqual([]);
});

test('插件 Toast 在全屏窗口内可见并可关闭', async ({ page, host: _host }) => {
	await page.goto('/?plugin-notices');
	await page.bringToFront();
	const widget = page.getByRole('region', { name: 'Counter Widget' });
	const increment = widget.getByRole('button', { name: 'Increment' });
	await increment.evaluate((button) => {
		const target = button.parentElement!;
		button.addEventListener('click', () => void target.requestFullscreen(), { once: true });
	});
	await increment.click();
	const toast = page.locator(':fullscreen [data-ui="toast"]');
	await expect(toast.getByText('Saved 1 item(s).')).toBeVisible();
	await toast.locator('.ui-toast__close').click();
	await expect(toast).toHaveCount(0);
	await increment.click();
	await expect(toast.getByText('Saved 2 item(s).')).toBeVisible();
	await page.evaluate(() => document.exitFullscreen());
	await expect(toast).toHaveCount(0);
	await expect(page.locator('[data-ui="toast"]').getByText('Saved 2 item(s).')).toBeVisible();
});

test('已安装管理弹窗在桌面和窄屏使用对应的默认宽度', async ({ page, host: _host }) => {
	await page.route(installedPluginsPath, (route) =>
		route.fulfill({
			json: {
				items: [
					{
						pluginId: '@nexus-terminal/test',
						version: '1.0.0',
						kind: 'application',
						hasBackend: false,
						dependsOn: {},
						source: { kind: 'local' },
						enabled: true,
						runtime: null,
						issue: null,
					},
				],
			},
		}),
	);

	await page.goto('/');
	for (const width of [1440, 390]) {
		await page.setViewportSize({ width, height: 900 });
		await page.getByRole('button', { name: 'Plugin Marketplace', exact: true }).click();
		const market = page.getByRole('region', { name: 'Plugin Marketplace', exact: true });
		await market.getByRole('button', { name: 'Manage installed plugins' }).click();
		for (const [name, title, defaultWidth] of [
			['Settings', 'Settings', 560],
			['Counter', 'Manage installed plugin', 680],
		] as const) {
			await market.getByRole('button', { name: 'Manage ' + name, exact: true }).click();
			const dialog = page.getByRole('dialog', { name: title, exact: true });
			await expect(dialog).toHaveCSS('width', Math.min(defaultWidth, width - 32) + 'px');
			if (width === 1440)
				await expect(dialog.getByRole('button', { name: 'Resize ' + title, exact: true })).toBeVisible();
			await dialog.getByRole('button', { name: 'Close application' }).click();
			await expect(dialog).toHaveCount(0);
		}
		await market.getByRole('button', { name: 'Close application', exact: true }).click();
		await expect(market).toHaveCount(0);
	}
});

test('桌面第六行可编辑保存，旋转与缩窗保留原始格位', async ({ page, host: _host }) => {
	const saved = Object.fromEntries(
		LayoutProfileSchema.options.map((profile) => [
			profile,
			{
				pages: [
					{
						id: 'home',
						tiles: [
							{ key: 'builtin:settings', x: 0, y: 0, w: 1, h: 1 },
							{ key: 'builtin:backup', x: 0, y: 2, w: 1, h: 1 },
							{ key: 'builtin:log', x: 0, y: 5, w: 1, h: 1 },
						],
					},
				],
				hidden: ['builtin:marketplace'],
				current: 'home',
			},
		]),
	);
	await page.addInitScript((value) => {
		if (!localStorage.getItem('nexus.desktop.pages'))
			localStorage.setItem('nexus.desktop.pages', JSON.stringify(value));
	}, saved);
	await page.setViewportSize({ width: 390, height: 340 });
	await page.goto('/');
	const desktop = page.locator('.desktop-shell');
	const canvas = page.locator('.desktop-canvas:not([inert])');
	const logTile = canvas.locator('[data-tile="builtin:log"]');
	await expect.poll(() => canvas.evaluate((el) => el.scrollHeight - el.clientHeight)).toBe(0);
	await expect(page.getByRole('status', { name: 'Page 1 of 2' })).toBeAttached();
	await page.getByRole('button', { name: 'Page 2' }).click();
	await expect(logTile.locator('.log-tile')).toBeInViewport({ ratio: 1 });

	for (const [width, height] of [
		[1366, 768],
		[1440, 720],
		[720, 760],
		[2560, 900],
		[390, 844],
		[320, 568],
	]) {
		await page.setViewportSize({ width, height });
		await expect.poll(() => canvas.evaluate((el) => el.scrollHeight - el.clientHeight)).toBe(0);
		await expect(logTile.locator('.log-tile')).toBeInViewport({ ratio: 1 });
		await expect(logTile).toHaveAttribute('gs-y', '5');
	}

	await page.setViewportSize({ width: 844, height: 390 });
	const frame = desktop.locator('.desktop-grid-frame');
	await expect.poll(async () => (await frame.boundingBox())!.width).toBeGreaterThan(780);
	await expect(page.getByRole('status', { name: 'Page 1 of 2' })).toBeAttached();
	await expect(canvas.locator('[data-tile="builtin:backup"] .grid-stack-item-content')).toBeInViewport({ ratio: 1 });
	await expect(canvas.locator('[data-tile="builtin:backup"]')).toHaveAttribute('gs-y', '2');
	await expect(logTile).toHaveCount(0);

	await page.setViewportSize({ width: 844, height: 320 });
	await desktop.locator('.dock-reveal').evaluate((button: HTMLElement) => button.click());
	await desktop.getByRole('button', { name: 'Edit desktop', exact: true }).click();
	const moveLogs = logTile.getByRole('button', { name: 'Move Logs', exact: true });
	await expect(canvas).toHaveCSS('overflow-y', 'auto');
	await moveLogs.scrollIntoViewIfNeeded();
	await expect(moveLogs).toBeInViewport({ ratio: 1 });
	await moveLogs.press('ArrowUp');
	await expect(logTile).toHaveAttribute('gs-y', '4');
	await moveLogs.press('ArrowDown');
	await expect(logTile).toHaveAttribute('gs-y', '5');
	await expect
		.poll(() =>
			page.evaluate(() => {
				const layout = JSON.parse(localStorage.getItem('nexus.desktop.pages')!);
				return layout.medium.pages[0].tiles.find((tile: { key: string }) => tile.key === 'builtin:log')?.y;
			}),
		)
		.toBe(5);
	await page.reload();
	await page.setViewportSize({ width: 844, height: 760 });
	await expect(logTile.locator('.log-tile')).toBeInViewport({ ratio: 1 });
	await expect(logTile).toHaveAttribute('gs-y', '5');
});

test('全局标题栏高度同时调整系统窗口与插件标签栏', async ({ page, host: _host }) => {
	await page.setViewportSize({ width: 1440, height: 1000 });
	await page.goto('/?host-controls');
	await page.getByRole('button', { name: 'Counter', exact: true }).click();
	const plugin = page.getByRole('region', { name: 'Counter', exact: true });
	const pluginBar = plugin.locator('.application-window__titlebar');
	await expect(pluginBar.locator('.window-tabs')).toBeVisible();
	await expect(pluginBar).toHaveCSS('height', '44px');
	await page.getByRole('button', { name: 'Settings', exact: true }).click();
	const settings = settingsWindow(page);
	await settings.getByRole('button', { name: 'Windows & controls', exact: true }).click();
	const control = settings.getByRole('combobox', { name: 'Window title bar height' });
	const settingsBar = settings.locator('.application-window__titlebar');
	for (const [label, height] of [
		['Compact', '36px'],
		['Comfortable', '52px'],
	]) {
		await control.click();
		await page.getByRole('option', { name: label, exact: true }).click();
		await expect(settingsBar).toHaveCSS('height', height);
		await expect(pluginBar).toHaveCSS('height', height);
	}
	await page.reload();
	await page.getByRole('button', { name: 'Settings', exact: true }).click();
	await settings.getByRole('button', { name: 'Windows & controls', exact: true }).click();
	await expect(control).toContainText('Comfortable');
	await expect(settingsBar).toHaveCSS('height', '52px');

	await page.setViewportSize({ width: 320, height: 800 });
	await expect(settingsBar).toHaveCSS('height', '52px');
	await expect(control).toHaveCSS('text-align', 'center');
	const selectedLabel = control.locator('.ui-select__value');
	await expect.poll(() => selectedLabel.evaluate((label) => label.scrollWidth - label.clientWidth)).toBe(0);
	await control.press('ArrowDown');
	await expect(page.getByRole('option', { name: 'Comfortable', exact: true })).toHaveCSS('text-align', 'center');
	await page.keyboard.press('Escape');
	await expect(control).toBeFocused();
});

test('弹窗标题栏高度独立保存并在宽屏和手机布局生效', async ({ page, host: _host }) => {
	await page.emulateMedia({ reducedMotion: 'reduce' });
	await page.setViewportSize({ width: 1440, height: 1000 });
	await page.goto('/');
	const settingsTile = page.getByRole('button', { name: 'Settings', exact: true });
	await settingsTile.click();
	const settings = settingsWindow(page);
	const windowBar = settingsWindow(page, true).locator('.application-window__titlebar');
	const dialogSize = settings.getByRole('combobox', { name: 'Dialog title bar height' });
	const changePassword = settings.getByRole('button', { name: 'Change password', exact: true });
	const dialog = page.getByRole('dialog', { name: 'Change password', exact: true });
	const dialogBar = dialog.locator('[data-ui-part="dialog-header"]');
	for (const [size, height] of [
		['Compact', '52px'],
		['Comfortable', '76px'],
	] as const) {
		await settings.getByRole('button', { name: 'Windows & controls', exact: true }).click();
		await dialogSize.click();
		await page.getByRole('option', { name: size, exact: true }).click();
		await settings.getByRole('button', { name: 'Account', exact: true }).click();
		await changePassword.click();
		await expect(dialogBar).toHaveCSS('height', height);
		await expect(windowBar).toHaveCSS('height', '44px');
		await page.keyboard.press('Escape');
		await expect(dialog).toBeHidden();
	}
	await page.reload();
	await settingsTile.click();
	await settings.getByRole('button', { name: 'Windows & controls', exact: true }).click();
	await expect(dialogSize).toContainText('Comfortable');
	await page.setViewportSize({ width: 320, height: 800 });
	await settings.getByRole('button', { name: 'Account', exact: true }).click();
	await changePassword.click();
	await expect(dialogBar).toHaveCSS('height', '54px');
	await expect(windowBar).toHaveCSS('height', '48px');
});

test('窗口布局只读取当前分档的位置', async ({ page, host: _host }) => {
	await page.emulateMedia({ reducedMotion: 'reduce' });
	await page.setViewportSize({ width: 1440, height: 1000 });
	await page.addInitScript(() => {
		const bounds = (width: number) => ({ x: 120, y: 40, width, height: 420 });

		localStorage.setItem(
			'nexus.windows.bounds',
			JSON.stringify({
				compact: { 'builtin:log': bounds(620), 'builtin:marketplace': bounds(720) },
				wide: { 'builtin:marketplace': bounds(760) },
			}),
		);
	});
	await page.goto('/');
	await page.getByRole('button', { name: 'Logs', exact: true }).click();
	const logs = page.getByRole('region', { name: 'Logs', exact: true });
	await expect.poll(async () => (await logs.boundingBox())?.width).toBe(900);
	await logs.getByRole('button', { name: 'Close application', exact: true }).click();
	await page.getByRole('button', { name: 'Plugin Marketplace', exact: true }).click();
	const market = page.getByRole('region', { name: 'Plugin Marketplace', exact: true });
	await expect.poll(async () => (await market.boundingBox())?.width).toBe(760);
});

test('窗口布局拒绝未定义的分档记录并使用默认位置', async ({ page, host: _host }) => {
	await page.emulateMedia({ reducedMotion: 'reduce' });
	await page.setViewportSize({ width: 1440, height: 1000 });
	await page.addInitScript(() => {
		const bounds = { x: 120, y: 40, width: 760, height: 420 };
		localStorage.setItem('nexus.windows.bounds', JSON.stringify({ narrow: {}, wide: { 'builtin:log': bounds } }));
	});
	await page.goto('/');
	await page.getByRole('button', { name: 'Logs', exact: true }).click();
	const logs = page.getByRole('region', { name: 'Logs', exact: true });
	await expect.poll(async () => (await logs.boundingBox())?.width).toBe(900);
});

test('恢复归档桌面的分页、跨页移动和内置窗口布局', async ({ page, host: _host }) => {
	await page.goto('/');
	const desktop = page.locator('.desktop-shell');
	await expect(desktop.getByRole('button', { name: 'Logs', exact: true })).toBeVisible();
	await expect(desktop.locator('.desktop-canvas')).toHaveCSS('overflow-y', 'clip');
	await expect(desktop.getByRole('button', { name: 'Next page' })).toHaveCSS('background-image', 'none');
	await desktop.getByRole('button', { name: 'Plugin Marketplace', exact: true }).click();
	const marketplace = page.getByRole('region', { name: 'Plugin Marketplace', exact: true });
	const marketplaceBody = marketplace.locator('.application-window__body');
	await expect(marketplaceBody).toBeVisible();
	await marketplace.getByRole('button', { name: 'Manage installed plugins' }).click();
	await expect(marketplace.getByRole('button', { name: 'Manage installed plugins' })).toHaveAttribute(
		'aria-pressed',
		'true',
	);
	await marketplace.getByRole('button', { name: 'Close application' }).click();
	const window = settingsWindow(page);
	await desktop.getByRole('button', { name: 'Settings', exact: true }).click();
	await expect(window.locator('[data-theme-option]')).toHaveCount(3);
	await expect(window.locator('.app-page-heading p, [data-ui-part="section-heading"] p')).toHaveCount(0);
	await window.getByRole('button', { name: 'Windows & controls', exact: true }).click();
	const slider = window.getByRole('slider', { name: 'Animation speed' });
	await slider.press('ArrowRight');
	await expect(slider).toHaveAttribute('aria-valuenow', '1.3');
	await window.getByRole('switch', { name: 'Motion effects' }).click();
	await expect(slider).toHaveAttribute('data-disabled', '');
	await window.getByRole('combobox', { name: 'Escape key action' }).click();
	await page.getByRole('option', { name: 'Close app', exact: true }).click();
	await page.keyboard.press('Escape');
	await expect(window).toHaveCount(0);

	const backup = page.getByRole('region', { name: 'Backup and Restore', exact: true });
	await desktop.getByRole('button', { name: 'Backup and Restore', exact: true }).click();
	await expect(backup.locator('.nexus-backup__sections')).toBeVisible();
	await expect(backup).toHaveCSS('width', '680px');
	await expect(backup).toHaveCSS('height', '492px');
	await expect
		.poll(() =>
			backup.evaluate((element) => {
				const body = element.querySelector<HTMLElement>('.application-window__body')!;
				const content = element.querySelector<HTMLElement>('.nexus-backup')!;
				const spare = body.clientHeight - content.offsetHeight;
				return spare >= 0 && spare <= 8;
			}),
		)
		.toBe(true);
	await expect(backup.locator('.nexus-backup').getByRole('heading', { name: 'Backup and Restore' })).toHaveCount(0);
	await expect(backup.locator('[data-ui-part="section-heading"] p, [data-ui="field"] p')).toHaveCount(0);
	await expect(desktop.locator('.backup-tile__caption')).toHaveCount(0);
	await expect(backup.getByLabel('Choose a backup file')).toHaveAttribute('accept', '.json');
	await backup.getByRole('button', { name: 'Close application' }).click();

	await desktop.locator('.dock-reveal').evaluate((button: HTMLElement) => button.click());
	await desktop.getByRole('button', { name: 'Edit desktop' }).click();
	await desktop.getByRole('button', { name: 'Add page' }).click();
	await expect(desktop.getByRole('status', { name: 'Page 2 of 2' })).toBeAttached();
	await desktop.getByRole('button', { name: 'Next page' }).click();
	await expect(desktop.getByRole('status', { name: 'Page 1 of 2' })).toBeAttached();
	await expect(desktop.locator('.desktop-grid-page')).toHaveCount(1);
	const tile = desktop.locator('[data-tile="builtin:settings"]');
	const handle = (await tile.getByRole('button', { name: 'Move Settings', exact: true }).boundingBox())!;
	const card = (await tile.boundingBox())!;
	const grid = (await desktop.locator('.desktop-grid-frame').boundingBox())!;
	const grabY = handle.y + handle.height / 2;
	await page.mouse.move(handle.x + handle.width / 2, grabY);
	await page.mouse.down();
	try {
		await page.mouse.move(grid.x + grid.width - 1, grabY, { steps: 8 });
		await expect(desktop.getByRole('status', { name: 'Page 2 of 2' })).toBeAttached();
		await expect(tile).toBeVisible();
		await page.mouse.move(grid.x + grid.width / 2, grid.y + card.height * 2 + grabY - card.y, { steps: 8 });
	} finally {
		await page.mouse.up();
	}
	await expect(tile).toHaveCount(1);
	await expect(tile).toHaveAttribute('gs-y', '2');
	await desktop.getByRole('button', { name: 'Remove page 2', exact: true }).click();
	await expect(desktop.getByRole('status', { name: 'Page 1 of 1' })).toBeAttached();
	await expect(tile).toHaveCount(1);
	await expect(desktop.getByRole('button', { name: 'Remove page 1', exact: true })).toBeDisabled();
});

test('桌面编辑控件使用当前应用名称，语言切换不修改保存的格位', async ({ page, host: _host }) => {
	await page.goto('/');
	const desktop = page.locator('.desktop-shell');
	const counter = desktop.locator('[data-tile="@nexus-terminal/test:applications:counter"]');
	await expect(counter.getByRole('button', { name: 'Counter', exact: true })).toBeVisible();
	const settings = desktop.locator('[data-tile="builtin:settings"]');

	const readLayout = () => page.evaluate(() => JSON.parse(localStorage.getItem('nexus.desktop.pages') ?? 'null'));

	const layout = await readLayout();
	expect(layout).not.toBeNull();
	for (const profile of LayoutProfileSchema.options)
		for (const savedPage of layout[profile].pages)
			for (const tile of savedPage.tiles) expect(tile).not.toHaveProperty('label');

	await settings.getByRole('button', { name: 'Settings', exact: true }).click();
	await page.getByRole('combobox', { name: 'Language' }).click();
	await page.getByRole('option', { name: '简体中文' }).click();
	await page.getByRole('region', { name: '设置', exact: true }).getByRole('button', { name: '关闭应用' }).click();

	await desktop.locator('.dock-reveal').evaluate((button: HTMLElement) => button.click());
	await desktop.getByRole('button', { name: '编辑桌面' }).click();
	await expect(counter.getByRole('button', { name: '移动计数器', exact: true })).toBeVisible();
	await expect(settings.getByRole('button', { name: '移动设置', exact: true })).toBeVisible();
	expect(await readLayout()).toEqual(layout);

	// Reload resolves translated names from active contributions without rewriting the saved positions.
	await page.reload();
	await expect(counter.getByRole('button', { name: '计数器', exact: true })).toBeVisible();
	await desktop.locator('.dock-reveal').evaluate((button: HTMLElement) => button.click());
	await desktop.getByRole('button', { name: '编辑桌面' }).click();
	await expect(counter.getByRole('button', { name: '移动计数器', exact: true })).toBeVisible();
	expect(await readLayout()).toEqual(layout);
});

test('桌面页面双向滑动，磁贴可直接拖到页码并保存', async ({ page, host: _host }) => {
	await page.setViewportSize({ width: 1440, height: 900 });
	await page.emulateMedia({ reducedMotion: 'no-preference' });
	await page.goto('/');
	const desktop = page.locator('.desktop-shell');
	await desktop.locator('.dock-reveal').evaluate((button: HTMLElement) => button.click());
	await desktop.getByRole('button', { name: 'Edit desktop' }).click();
	await desktop.getByRole('button', { name: 'Add page' }).click();
	await expect(desktop.getByRole('status', { name: 'Page 2 of 2' })).toBeAttached();

	const first = desktop.getByRole('button', { name: 'Page 1', exact: true });
	const motion = await first.evaluate(async (button: HTMLElement) => {
		button.click();
		await new Promise(requestAnimationFrame);
		return [...document.querySelectorAll('.desktop-grid-page')].flatMap((element) =>
			element
				.getAnimations()
				.flatMap(({ effect }) =>
					effect instanceof KeyframeEffect ? effect.getKeyframes().map(({ transform }) => transform) : [],
				),
		);
	});
	expect(motion).toContain('translateX(100%)');
	expect(motion).toContain('translateX(-100%)');
	await expect(desktop.locator('.desktop-grid-page')).toHaveCount(1);

	const tile = desktop.locator('[data-tile="builtin:settings"]');
	const handle = (await tile.getByRole('button', { name: 'Move Settings', exact: true }).boundingBox())!;
	const second = desktop.getByRole('button', { name: 'Page 2', exact: true });
	const destination = (await second.boundingBox())!;
	await page.mouse.move(handle.x + handle.width / 2, handle.y + handle.height / 2);
	await page.mouse.down();
	await page.mouse.move(destination.x + destination.width / 2, destination.y + destination.height / 2, { steps: 12 });
	await expect(second).toHaveAttribute('data-drop-target', 'true');
	await page.mouse.up();
	await expect(desktop.getByRole('status', { name: 'Page 2 of 2' })).toBeAttached();
	await expect(tile).toHaveCount(1);
	await expect(desktop.locator('.desktop-grid-page')).toHaveCount(1);
	await page.reload();
	await expect(desktop.getByRole('status', { name: 'Page 2 of 2' })).toBeAttached();
	await expect(tile.getByRole('button', { name: 'Settings', exact: true })).toBeVisible();
	await first.click();
	await expect(tile).toHaveCount(0);
});

test('窗口最大化和还原遵循动画设置，布局直接更新到目标尺寸', async ({ page, host: _host }) => {
	await page.emulateMedia({ reducedMotion: 'no-preference' });
	await page.setViewportSize({ width: 1440, height: 1000 });
	await page.goto('/');
	await page.getByRole('button', { name: 'Settings', exact: true }).click();
	const settings = settingsWindow(page);
	const initial = await settings.evaluate((element: HTMLElement) => ({
		width: element.offsetWidth,
		height: element.offsetHeight,
	}));

	function changeMode(name: string) {
		return settings.getByRole('button', { name, exact: true }).evaluate(async (button: HTMLElement) => {
			const frame = button.closest<HTMLElement>('.application-window')!;
			await Promise.allSettled(frame.getAnimations().map(({ finished }) => finished));
			button.click();
			await new Promise(requestAnimationFrame);
			const animations = frame.getAnimations();
			const moving = animations.some(
				({ effect }) =>
					effect instanceof KeyframeEffect && effect.getKeyframes().some(({ transform }) => !!transform),
			);
			const size = { width: frame.offsetWidth, height: frame.offsetHeight };
			await Promise.allSettled(animations.map(({ finished }) => finished));
			return { moving, size };
		});
	}

	const full = { width: 1440, height: 1000 };
	expect(await changeMode('Maximize')).toEqual({ moving: true, size: full });
	expect(await changeMode('Restore window')).toEqual({ moving: true, size: initial });

	await changeMode('Maximize');
	await settings
		.getByRole('button', { name: 'Restore window', exact: true })
		.evaluate(async (button: HTMLElement) => {
			const frame = button.closest<HTMLElement>('.application-window')!;
			button.click();
			await new Promise(requestAnimationFrame);
			const motion = frame.getAnimations()[0]!;
			motion.pause();
			motion.currentTime = 35;
		});
	// 缩放手柄只在右下三角命中；暂停变换时，正中心会因坐标取整落到斜边外。
	const grip = settings.getByRole('button', { name: 'Resize Settings', exact: true });
	const start = await grip.evaluate((element) => {
		const box = element.getBoundingClientRect();
		const x = Math.floor(box.left + box.width * 0.7);
		const y = Math.floor(box.top + box.height * 0.7);
		return { x, y, hit: document.elementFromPoint(x, y) === element };
	});
	expect(start.hit).toBe(true);
	await page.mouse.move(start.x, start.y);
	await page.mouse.down();
	await page.mouse.move(start.x + 16, start.y, { steps: 5 });
	await page.mouse.up();
	await expect.poll(() => settings.evaluate((frame: HTMLElement) => frame.offsetWidth)).toBe(initial.width + 16);

	await settings.getByRole('button', { name: 'Windows & controls', exact: true }).click();
	await settings.getByRole('switch', { name: 'Motion effects' }).click();
	await expect(page.locator('html')).toHaveAttribute('data-ui-motion', 'reduced');
	expect(await changeMode('Maximize')).toEqual({ moving: false, size: full });
});

test('弹窗入场期间调整宽度使用完整尺寸', async ({ page, host: _host }) => {
	await page.emulateMedia({ reducedMotion: 'no-preference' });
	await page.setViewportSize({ width: 1440, height: 900 });
	await page.goto('/');
	const reveal = page.getByRole('button', { name: 'Show toolbar', exact: true });
	await reveal.evaluate((button: HTMLElement) => button.click());
	await page.getByRole('button', { name: 'Edit desktop', exact: true }).click();
	const add = page.getByRole('button', { name: 'Add tile', exact: true });
	const dialog = page.getByRole('dialog', { name: 'Add tile', exact: true });
	const resize = dialog.getByRole('button', { name: 'Resize Add tile', exact: true });

	const width = () => dialog.evaluate((element: HTMLElement) => element.offsetWidth);

	for (const input of ['keyboard', 'pointer'] as const) {
		if (await reveal.isVisible()) await reveal.evaluate((button: HTMLElement) => button.click());
		await add.evaluate(async (button: HTMLElement) => {
			button.click();
			await new Promise(requestAnimationFrame);
			const entrance = document.querySelector('[data-ui="dialog"]')!.getAnimations()[0]!;
			entrance.pause();
			entrance.currentTime = 0;
		});
		const before = await width();
		if (input === 'keyboard') await resize.press('ArrowRight');
		else await dragFrom(page, resize, 16, 0);
		await expect.poll(width).toBe(before + 16);
		await dialog.getByRole('button', { name: 'Close application', exact: true }).click();
		await expect(dialog).toHaveCount(0);
	}
});

test('从左上边缘缩放弹窗到视口边界时，右下角保持原位', async ({ page, host: _host }) => {
	await page.emulateMedia({ reducedMotion: 'reduce' });
	await page.setViewportSize({ width: 1440, height: 900 });
	await page.goto('/');
	await page
		.getByRole('button', { name: 'Show toolbar', exact: true })
		.evaluate((button: HTMLElement) => button.click());
	await page.getByRole('button', { name: 'Edit desktop', exact: true }).click();
	await page.getByRole('button', { name: 'Add tile', exact: true }).click();
	const dialog = page.getByRole('dialog', { name: 'Add tile', exact: true });
	await expect(dialog).toBeVisible();
	const original = (await dialog.boundingBox())!;
	const handle = dialog.locator('[data-ui-resize-edges="top left"]');
	const grip = (await handle.boundingBox())!;
	await dragFrom(page, handle, 1 - grip.x - grip.width / 2, 1 - grip.y - grip.height / 2);
	const resized = (await dialog.boundingBox())!;
	expect(resized.x).toBeCloseTo(16, 0);
	expect(resized.y).toBeCloseTo(16, 0);
	expect(resized.x + resized.width).toBeCloseTo(original.x + original.width, 0);
	expect(resized.y + resized.height).toBeCloseTo(original.y + original.height, 0);
});

for (const input of ['键盘', '指针'] as const) {
	test(`${input}放大靠近视口边缘的窗口时只移动右下角`, async ({ page, host: _host }) => {
		await page.emulateMedia({ reducedMotion: 'reduce' });
		await page.setViewportSize({ width: 1440, height: 900 });
		await page.addInitScript(() => {
			localStorage.setItem(
				'nexus.windows.bounds',
				JSON.stringify({ wide: { 'builtin:settings': { x: 1010, y: 620, width: 400, height: 250 } } }),
			);
		});
		await page.goto('/');
		await page.getByRole('button', { name: 'Settings', exact: true }).click();
		const settings = settingsWindow(page);
		const resize = settings.getByRole('button', { name: 'Resize Settings', exact: true });
		await expect(settings).toBeVisible();
		expect(await settings.boundingBox()).toEqual({ x: 1010, y: 620, width: 400, height: 250 });
		if (input === '键盘') {
			await resize.press('Shift+ArrowRight');
			await resize.press('Shift+ArrowDown');
		} else {
			const grip = (await resize.boundingBox())!;
			await dragFrom(page, resize, 1439 - grip.x - grip.width / 2, 899 - grip.y - grip.height / 2);
		}
		expect(await settings.boundingBox()).toEqual({ x: 1010, y: 620, width: 430, height: 280 });
	});
}

for (const release of ['正常松开', '松开前关闭', '丢失抬起事件', '松开前切换分档'] as const) {
	test(`设置窗口拖动缩放后关闭重开保留尺寸（${release}）`, async ({ page, host: _host }) => {
		await page.setViewportSize({ width: 1440, height: 960 });
		await page.goto('/');
		const launcher = page.getByRole('button', { name: 'Settings', exact: true });
		const settings = settingsWindow(page);
		const close = settings.getByRole('button', { name: 'Close application' });
		await launcher.click();
		await settings.evaluate(async (root) => Promise.allSettled(root.getAnimations().map((a) => a.finished)));
		const initial = (await settings.boundingBox())!;
		const grip = (await settings.getByRole('button', { name: 'Resize Settings' }).boundingBox())!;
		const x = grip.x + grip.width * 0.75;
		const y = grip.y + grip.height * 0.75;
		await page.mouse.move(x, y);
		await page.mouse.down();
		await page.mouse.move(x + 80, y - 40, { steps: 5 });
		const resized = { ...initial, width: initial.width + 80, height: initial.height - 40 };
		await expect.poll(() => settings.boundingBox()).toEqual(resized);

		if (release === '松开前切换分档') {
			await page.setViewportSize({ width: 1100, height: 960 });
			await expect.poll(async () => (await settings.boundingBox())?.width).toBe(initial.width);
			await page.mouse.move(980, y - 70);
		}
		if (release === '松开前关闭') await close.press('Enter');
		if (release === '丢失抬起事件') {
			await page.evaluate(() =>
				window.addEventListener('pointerup', (event) => event.stopPropagation(), { capture: true, once: true }),
			);
		}
		await page.mouse.up();
		if (release === '松开前切换分档') {
			expect((await settings.boundingBox())?.width).toBe(initial.width);
			expect(
				await page.evaluate(() => JSON.parse(localStorage.getItem('nexus.windows.bounds')!).medium),
			).toBeUndefined();
			await page.setViewportSize({ width: 1440, height: 960 });
			await expect.poll(() => settings.boundingBox()).toEqual(resized);
		}
		if (release !== '松开前关闭') await close.click();
		await expect(settings).toHaveCount(0);
		await launcher.click();
		await expect.poll(() => settings.boundingBox()).toEqual(resized);
		await page.reload();
		await launcher.click();
		await expect.poll(() => settings.boundingBox()).toEqual(resized);
	});
}

test('窗口尺寸、最大化、最小化和分档恢复不丢失应用状态', async ({ page, host: _host }) => {
	await page.emulateMedia({ reducedMotion: 'reduce' });
	await page.setViewportSize({ width: 1440, height: 1000 });
	await page.goto('/');
	const launcher = page.getByRole('button', { name: 'Counter', exact: true });
	await launcher.click();
	const window = page.getByRole('region', { name: 'Counter', exact: true });
	await window.getByRole('button', { name: 'Increment', exact: true }).click();
	await expect(window.getByText('Count: 1')).toBeVisible();
	const initial = (await window.boundingBox())!;
	const handle = window.getByRole('button', { name: 'Resize Counter', exact: true });
	await handle.press('ArrowRight');
	await handle.press('Shift+ArrowDown');
	await expect.poll(async () => (await window.boundingBox())?.width).toBe(initial.width + 16);
	await expect.poll(async () => (await window.boundingBox())?.height).toBe(initial.height + 48);
	const resized = (await window.boundingBox())!;

	const readBounds = () => page.evaluate(() => JSON.parse(localStorage.getItem('nexus.windows.bounds') ?? 'null'));

	await expect.poll(readBounds).not.toBeNull();
	const saved = await readBounds();

	await window.getByRole('button', { name: 'Maximize', exact: true }).click();
	await expect(window).toHaveClass(/is-maximized/u);
	await expect.poll(async () => (await window.boundingBox())?.width).toBe(1440);
	await expect(handle).toHaveCount(0);
	await window.getByRole('button', { name: 'Restore window', exact: true }).click();
	await expect.poll(() => window.boundingBox()).toEqual(resized);

	await window.getByRole('button', { name: 'Minimize', exact: true }).click();
	await expect(window).toBeHidden();
	await launcher.click();
	await expect(window.getByText('Count: 1')).toBeVisible();
	await expect.poll(() => window.boundingBox()).toEqual(resized);
	await page.setViewportSize({ width: 390, height: 600 });
	await expect(window).toHaveClass(/is-compact/u);
	await expect.poll(async () => (await window.boundingBox())?.width).toBe(390);
	await expect(handle).toHaveCount(0);
	await expect(window.getByText('Count: 1')).toBeVisible();
	await page.setViewportSize({ width: 1440, height: 1000 });
	await expect.poll(() => window.boundingBox()).toEqual(resized);
	expect(await readBounds()).toEqual(saved);

	await window.getByRole('button', { name: 'Close application', exact: true }).click();
	await expect(window).toHaveCount(0);
	await page.reload();
	await launcher.click();
	await expect.poll(() => window.boundingBox()).toEqual(resized);
	await expect(window.getByText('Count: 0')).toBeVisible();
	expect(await readBounds()).toEqual(saved);
});

test.describe('窄屏触屏历史导航', () => {
	test.use({ hasTouch: true, isMobile: true, viewport: { width: 390, height: 844 } });

	test.beforeEach(async ({ page, host: _host }) => {
		await page.route('**/before-nexus', (route) =>
			route.fulfill({ contentType: 'text/html', body: '<h1>Previous page</h1>' }),
		);
		await page.goto('/before-nexus');
		await page.goto('/');
	});

	test('浏览器返回依次关闭弹窗、最小化应用并离开桌面', async ({ page }) => {
		const tile = page.getByRole('button', { name: 'Plugin Marketplace', exact: true });
		const market = page.getByRole('region', { name: 'Plugin Marketplace', exact: true });
		await tile.tap();
		await market.getByRole('button', { name: 'Manage installed plugins' }).tap();
		await market.getByRole('button', { name: 'Search', exact: true }).tap();
		await market.getByRole('searchbox').fill('Logs');
		await market.getByRole('button', { name: 'Manage Logs', exact: true }).tap();
		const details = page.getByRole('dialog', { name: 'Logs', exact: true });
		await expect(details).toBeVisible();

		await page.goBack();
		await expect(details).toBeHidden();
		await expect(market).toBeVisible();
		await expect(market.getByRole('searchbox')).toHaveValue('Logs');
		await page.goBack();
		await expect(market).toBeHidden();
		await expect(tile).toBeVisible();

		await tile.tap();
		await expect(market.getByRole('searchbox')).toHaveValue('Logs');
		await page.goBack();
		await expect(tile).toBeVisible();
		await page.goBack({ waitUntil: 'commit' });
		await expect(page.getByRole('heading', { name: 'Previous page' })).toBeVisible();
	});

	test('手动关闭选择框和应用后浏览器可以直接离开桌面', async ({ page }) => {
		const baseState = await page.evaluate(() => history.state);
		await page.getByRole('button', { name: 'Settings', exact: true }).tap();
		const settings = settingsWindow(page);
		await settings.getByRole('button', { name: 'Windows & controls', exact: true }).tap();
		const select = settings.getByRole('combobox', { name: 'Escape key action' });
		const option = page.getByRole('option', { name: 'Close app' });
		await select.tap();
		await expect(option).toBeVisible();
		await page.goBack();
		await expect(option).toBeHidden();
		await expect(settings).toBeVisible();

		await select.tap();
		await expect(option).toBeVisible();
		await page.keyboard.press('Escape');
		await expect(option).toBeHidden();
		await expect(settings).toBeVisible();
		await settings.getByRole('button', { name: 'Close application' }).tap();
		await expect(settings).toBeHidden();
		await expect.poll(() => page.evaluate(() => history.state)).toEqual(baseState);
		await page.goBack({ waitUntil: 'commit' });
		await expect(page.getByRole('heading', { name: 'Previous page' })).toBeVisible();
	});

	test('转到宽屏时保留应用窗口并清理窄屏历史', async ({ page }) => {
		const baseState = await page.evaluate(() => history.state);
		await page.getByRole('button', { name: 'Settings', exact: true }).tap();
		const settings = settingsWindow(page);
		await expect(settings).toBeVisible();
		await page.setViewportSize({ width: 1024, height: 844 });
		await expect.poll(() => page.evaluate(() => history.state)).toEqual(baseState);
		await expect(settings).toBeVisible();
		await page.goBack({ waitUntil: 'commit' });
		await expect(page.getByRole('heading', { name: 'Previous page' })).toBeVisible();
	});

	test('重新加载窗口后的桌面可以直接返回上一页', async ({ page }) => {
		const tile = page.getByRole('button', { name: 'Settings', exact: true });
		await tile.tap();
		await expect(settingsWindow(page)).toBeVisible();
		await page.reload();
		await expect(tile).toBeVisible();
		await expect.poll(() => page.evaluate(() => history.state)).toBeNull();
		await page.goBack({ waitUntil: 'commit' });
		await expect(page.getByRole('heading', { name: 'Previous page' })).toBeVisible();
	});
});

test('窄屏窗口跟随键盘遮挡后的可视区域并在收起时恢复', async ({ page, host: _host }) => {
	await page.emulateMedia({ reducedMotion: 'reduce' });
	await page.setViewportSize({ width: 390, height: 844 });
	await page.goto('/');
	await expect(page.locator('meta[name="viewport"]')).toHaveAttribute(
		'content',
		/interactive-widget=resizes-content/u,
	);
	await page.getByRole('button', { name: 'Counter', exact: true }).click();
	const counter = page.getByRole('region', { name: 'Counter', exact: true });

	const bounds = () => counter.boundingBox();

	await expect.poll(bounds).toEqual({ x: 0, y: 0, width: 390, height: 844 });

	async function setVisualViewport(height: number, offsetTop: number, scale: number) {
		await page.evaluate(
			(values) => {
				const viewport = window.visualViewport!;
				for (const [key, value] of Object.entries(values))
					Object.defineProperty(viewport, key, { configurable: true, value });
				viewport.dispatchEvent(new Event(values.offsetTop ? 'scroll' : 'resize'));
			},
			{ height, offsetTop, scale },
		);
	}

	await setVisualViewport(520, 0, 1);
	await expect.poll(bounds).toEqual({ x: 0, y: 0, width: 390, height: 520 });
	await setVisualViewport(520, 30, 1);
	await expect.poll(bounds).toEqual({ x: 0, y: 30, width: 390, height: 520 });
	await setVisualViewport(520, 30, 1.5);
	await expect.poll(bounds).toEqual({ x: 0, y: 0, width: 390, height: 844 });
	await setVisualViewport(520, 0, 1);
	await page.setViewportSize({ width: 390, height: 520 });
	await expect.poll(bounds).toEqual({ x: 0, y: 0, width: 390, height: 520 });
	await setVisualViewport(844, 0, 1);
	await page.setViewportSize({ width: 390, height: 844 });
	await expect.poll(bounds).toEqual({ x: 0, y: 0, width: 390, height: 844 });
});

test('桌面卡片在编辑模式可以拖动并使用唯一的角落手柄缩放', async ({ page, host: _host }) => {
	await page.goto('/');
	const desktop = page.locator('.desktop-shell');
	const tile = desktop.locator('[data-tile="builtin:settings"]');
	const move = tile.getByRole('button', { name: 'Move Settings', exact: true });
	const resize = tile.locator('.desktop-tile__resize');
	const settings = settingsWindow(page);

	const reveal = () => desktop.locator('.dock-reveal').evaluate((button: HTMLElement) => button.click());

	async function drag(handle: Locator, dx: number, dy: number) {
		const box = (await handle.boundingBox())!;
		const x = box.x + box.width / 2;
		const y = box.y + box.height / 2;
		await page.mouse.move(x, y);
		await page.mouse.down();
		await page.mouse.move(x + dx, y + dy, { steps: 8 });
		await page.mouse.up();
	}

	await reveal();
	await desktop.getByRole('button', { name: 'Edit desktop' }).click();
	await expect(move).toBeVisible();
	await expect(tile.getByRole('button', { name: 'Resize Settings', exact: true })).toHaveCount(0);
	const initial = (await tile.boundingBox())!;
	const row = Number(await tile.getAttribute('gs-y'));
	const width = Number((await tile.getAttribute('gs-w')) ?? '1');
	const height = Number((await tile.getAttribute('gs-h')) ?? '1');
	await drag(move, 0, (initial.height / height) * 2);
	await expect(tile).toHaveAttribute('gs-y', String(row + 2));
	await expect(settings).toHaveCount(0);

	await expect(tile.locator('.ui-resizable-handle')).toHaveCount(1);
	await expect(resize).toHaveClass(/\bui-resizable-se\b/u);
	await drag(resize, initial.width / width, 0);
	await expect(tile).toHaveAttribute('gs-w', String(width + 1));

	await reveal();
	await desktop.getByRole('button', { name: 'Finish editing' }).click();
	await expect(resize).toBeHidden();
	await tile.getByRole('button', { name: 'Settings', exact: true }).click();
	await expect(settings).toBeVisible();
	await settings.getByRole('button', { name: 'Close application' }).click();
	await expect(settings).toHaveCount(0);

	await reveal();
	await desktop.getByRole('button', { name: 'Edit desktop' }).click();
	await drag(move, 0, initial.height / height);
	await expect(tile).toHaveAttribute('gs-y', String(row + 3));
	await page.reload();
	await expect(tile).toHaveAttribute('gs-y', String(row + 3));
	await expect(tile).toHaveAttribute('gs-w', String(width + 1));
});

test('选择框保留淡入，下拉菜单默认直接展开并支持显式淡入', async ({ page, host: _host }) => {
	const warnings: string[] = [];
	page.on('pageerror', (error) => warnings.push(error.stack ?? error.message));
	page.on('console', (event) => {
		if (event.type() === 'warning' || event.type() === 'error') warnings.push(event.text());
	});
	await page.emulateMedia({ reducedMotion: 'no-preference' });
	await page.addInitScript(() => {
		const animate = Element.prototype.animate;
		Element.prototype.animate = function (...args: Parameters<typeof animate>) {
			const animation = Reflect.apply(animate, this, args) as Animation;
			if (this instanceof HTMLElement) {
				const effect = animation.effect as KeyframeEffect;
				const before = JSON.parse(this.dataset.testFrames ?? '[]') as Keyframe[][];
				this.dataset.testFrames = JSON.stringify([...before, effect.getKeyframes()]);
				const popper = this.closest<HTMLElement>('[data-reka-popper-content-wrapper]');
				if (popper) this.dataset.testPopperTransform = popper.style.transform;
			}
			return animation;
		};
	});

	async function popupFrames(popup: Locator): Promise<Keyframe[][]> {
		await expect(popup).toBeVisible();
		return popup.evaluate((element) => {
			const popper = element.closest('[data-reka-popper-content-wrapper]');
			return [element, popper].flatMap(
				(target) => JSON.parse(target?.getAttribute('data-test-frames') ?? '[]') as Keyframe[][],
			);
		});
	}

	async function expectFade(popup: Locator): Promise<void> {
		const frames = await popupFrames(popup);
		expect(frames).toContainEqual(
			expect.arrayContaining([
				expect.objectContaining({ opacity: '0' }),
				expect.objectContaining({ opacity: '1' }),
			]),
		);
		for (const frame of frames.flat()) {
			expect(frame.transform).toBeUndefined();
			expect(frame.translate).toBeUndefined();
			expect(frame.scale).toBeUndefined();
		}
	}

	await page.goto('/?host-controls');
	await page.getByRole('button', { name: 'Settings', exact: true }).click();
	const language = page.getByRole('combobox', { name: 'Language' });
	await language.press('ArrowDown');
	const options = page.getByRole('listbox');
	await expect(options).toHaveAttribute('data-test-popper-transform', /^translate\([^%]+px, [^%]+px\)$/);
	await expect(options.locator('..')).not.toHaveAttribute('data-test-frames', /./);
	await expectFade(options);
	const fromTop = (await options.getAttribute('data-side')) === 'top';
	const selectFrames = await popupFrames(options);
	expect(selectFrames.flat()).toEqual(
		expect.arrayContaining([
			expect.objectContaining({ clipPath: fromTop ? 'inset(18px -48px -48px)' : 'inset(-48px -48px 18px)' }),
			expect.objectContaining({ clipPath: 'inset(-48px)' }),
		]),
	);
	await expect(options.getByRole('option', { selected: true })).toBeFocused();
	await expect(options).toHaveCSS('clip-path', 'none');
	await page.keyboard.press('Escape');
	await expect(language).toBeFocused();
	await page
		.getByRole('region', { name: 'Settings', exact: true })
		.getByRole('button', { name: 'Close application' })
		.click();
	await page.getByRole('button', { name: 'Counter', exact: true }).click();
	for (const name of ['Fixture sort', 'Fixture layout']) {
		const trigger = page.getByRole('button', { name, exact: true });
		await trigger.click();
		const menu = page.getByRole('menu', { name });
		expect(await popupFrames(menu)).toEqual([]);
		await expect(menu).toHaveCSS('clip-path', 'none');
		await page.keyboard.press('Escape');
		await expect(menu).toHaveCount(0);
		await expect(trigger).toBeFocused();
	}
	const fade = page.getByRole('button', { name: 'Fixture fade layout', exact: true });
	await fade.click();
	const fadeMenu = page.getByRole('menu', { name: 'Fixture fade layout' });
	await expectFade(fadeMenu);
	await page.keyboard.press('Escape');
	await expect(fadeMenu).toHaveCount(0);
	await expect(fade).toBeFocused();
	expect(warnings).toEqual([]);
});

test('窗口缩放动画期间选择框弹层保持触发器的布局宽度', async ({ page, host: _host }) => {
	await page.emulateMedia({ reducedMotion: 'reduce' });
	await page.addInitScript(() => {
		const errors: string[] = [];
		Object.assign(window, { resizeObserverErrors: errors });
		window.addEventListener('error', ({ message }) => {
			if (message?.startsWith('ResizeObserver loop')) errors.push(message);
		});
	});
	await page.goto('/?host-controls');
	await page.getByRole('button', { name: 'Settings', exact: true }).click();
	const settings = settingsWindow(page, true);
	const language = page.getByRole('combobox', { name: 'Language', includeHidden: true });
	const options = page.getByRole('listbox');
	await settings.evaluate((element) => {
		element.style.scale = '0.9';
	});
	const width = await language.evaluate((element: HTMLElement) => element.offsetWidth);
	await language.press('ArrowDown');
	await expect(options).toHaveCSS('min-width', `${width}px`);

	await settings.evaluate(async (element) => {
		for (const scale of [0.92, 0.94, 0.96, 0.98, 1]) {
			await new Promise<void>((resolve) => {
				requestAnimationFrame(() => {
					element.style.scale = String(scale);
					resolve();
				});
			});
		}
	});
	await expect(options).toHaveCSS('min-width', `${width}px`);
	await language.evaluate((element) => {
		element.closest<HTMLElement>('.settings-language')!.style.inlineSize = '180px';
	});
	await expect.poll(() => language.evaluate((element: HTMLElement) => element.offsetWidth)).toBe(180);
	await expect(options).toHaveCSS('min-width', '180px');
	await page.keyboard.press('Escape');
	await expect(language).toBeFocused();
	const errors = await page.evaluate(
		() => (window as Window & { resizeObserverErrors?: string[] }).resizeObserverErrors,
	);
	expect(errors).toEqual([]);
});

test('系统减少动态效果时保留动画偏好，速度控件在动画可用时恢复', async ({ page, host: _host }) => {
	await page.emulateMedia({ reducedMotion: 'reduce' });
	await page.goto('/');
	await page.getByRole('button', { name: 'Settings', exact: true }).click();
	const settings = settingsWindow(page);
	await settings.getByRole('button', { name: 'Windows & controls', exact: true }).click();
	const slider = settings.getByRole('slider', { name: 'Animation speed' });
	await expect(settings.getByRole('heading', { name: 'Windows & controls', exact: true })).toBeVisible();
	await expect(settings.getByRole('switch', { name: 'Motion effects' })).toBeChecked();
	await expect(slider).toHaveAttribute('data-disabled', '');
	await expect(settings.getByText('Your system is set to reduce motion.')).toBeVisible();
	await page.emulateMedia({ reducedMotion: 'no-preference' });
	await expect(slider).not.toHaveAttribute('data-disabled', '');
	await expect(page.locator('html')).toHaveAttribute('data-ui-motion', 'full');
});

test('桌面卡片保留圆角键盘焦点，鼠标收起和关闭窗口不留下焦点圈', async ({ page, host: _host }) => {
	await page.goto('/');
	const launcher = page.locator('[data-tile="builtin:settings"]').getByRole('button', { name: 'Settings' });
	const settings = settingsWindow(page);

	await expect(launcher).toHaveCSS('border-radius', '21px');
	await launcher.click();
	const stack = await settings.evaluate((element) => getComputedStyle(element).zIndex);
	await settings.locator('.application-window__identity').click();
	await expect(settings).toHaveCSS('z-index', stack);
	await settings.getByRole('button', { name: 'Minimize' }).click();
	await expect(settings).toBeHidden();
	await expect(launcher).toHaveCSS('outline-style', 'none');

	await launcher.click();
	await settings.getByRole('button', { name: 'Close application' }).click();
	await expect(settings).toHaveCount(0);
	await expect(launcher).toHaveCSS('outline-style', 'none');

	await page.keyboard.press('Tab');
	await launcher.focus();
	await expect(launcher).toHaveCSS('outline-style', 'solid');
	await launcher.press('Enter');
	await expect(settings).toBeFocused();
	await page.keyboard.press('Escape');
	await expect(settings).toBeHidden();
	await expect(launcher).toBeFocused();
	await expect(launcher).toHaveCSS('outline-style', 'solid');

	const icon = page.locator('[data-tile="builtin:log"]').getByRole('button', { name: 'Logs' });
	await icon.focus();
	await expect(icon).toHaveCSS('border-radius', '19px');
});

for (const scenario of ['refresh', 'refresh-failed', 'cache-read-failed']) {
	test(`市场首次展示同一份目录的所有分组（${scenario}）`, async ({ page, host: _host }) => {
		const refreshFailed = scenario === 'refresh-failed';
		const id = randomUUID();
		const entered = Promise.withResolvers<void>();
		const release = Promise.withResolvers<void>();
		let refreshed = false;

		await page.route('**/api/plugins/*/repositories', (route) =>
			route.fulfill({
				json: {
					items: [{ id, label: 'Nexus Terminal', url: 'https://example.test/catalog.json', official: true }],
				},
			}),
		);
		await page.route('**/api/plugins/*/repositories/' + id + '/refresh', async (route) => {
			expect(route.request().method()).toBe('POST');
			entered.resolve();
			await release.promise;
			refreshed = !refreshFailed;
			await route.fulfill({ status: refreshFailed ? 503 : 204 });
		});
		await page.route('**/api/plugins/*/plugins', (route) => {
			if (scenario === 'cache-read-failed' && !refreshed) return route.fulfill({ status: 503 });
			return route.fulfill({
				json: {
					items: (refreshed ? ['application', 'extension'] : ['application']).map((kind) => {
						const name = '@test/catalog-' + kind;
						return {
							id: name,
							versions: [
								{
									repositoryId: id,
									distributions: [],
									package: {
										name,
										version: refreshed ? '1.1.0' : '1.0.0',
										description: (refreshed ? 'Refreshed ' : 'Cached ') + kind,
										type: 'module',
										peerDependencies: { 'nexus-terminal': '^' + hostVersion },
										nexus: {
											kind,
											entry:
												kind === 'application'
													? { frontend: 'index.mjs' }
													: { backend: 'index.mjs' },
										},
									},
								},
							],
						};
					}),
				},
			});
		});
		await page.addInitScript(() => {
			const observer = new MutationObserver(() => {
				const groups = [...document.querySelectorAll<HTMLElement>('.market-discover .catalog-section')];
				if (!groups.length) return;
				document.documentElement.dataset.firstCatalogGroups = groups
					.map((group) => group.dataset.kind)
					.join(',');
				observer.disconnect();
			});
			observer.observe(document, { childList: true, subtree: true });
		});

		await page.goto('/');
		await page.getByRole('button', { name: 'Plugin Marketplace', exact: true }).click();
		const market = page.getByRole('region', { name: 'Plugin Marketplace', exact: true });
		try {
			await entered.promise;
			if (scenario === 'cache-read-failed') {
				await expect(market.getByRole('status', { name: 'Loading repositories…', exact: true })).toBeVisible();
				await expect(market.locator('.catalog-section')).toHaveCount(0);
			} else {
				await expect(market.getByText('Cached application', { exact: true })).toBeVisible();
				await expect(market.locator('.catalog-card')).toHaveCount(1);
			}
		} finally {
			release.resolve();
		}
		await expect(page.locator('html')).toHaveAttribute('data-first-catalog-groups', 'application,extension');
		if (refreshFailed) {
			await expect(market.getByText('Cached application', { exact: true })).toBeVisible();
			await expect(market.getByText('No plugins to discover yet', { exact: true })).toBeVisible();
		} else {
			await expect(market.getByText('Refreshed application', { exact: true })).toBeVisible();
			await expect(market.getByText('Refreshed extension', { exact: true })).toBeVisible();
			await page.setViewportSize({ width: 390, height: 740 });
			await expect(market.locator('.catalog-section')).toHaveCount(2);
		}
	});
}

test('市场窗口重开先显示会话缓存，再按后台返回的目录更新', async ({ page, host: _host }) => {
	const repositoryId = randomUUID();
	const pluginId = '@test/cached-catalog';
	let description = 'Cached description';
	let catalogReads = 0;
	let hold: { entered: () => void; release: Promise<void>; status: number } | undefined;
	await page.route('**/api/plugins/*/repositories', (route) =>
		route.fulfill({
			json: {
				items: [
					{ id: repositoryId, label: 'Official', url: 'https://example.com/catalog.json', official: true },
				],
			},
		}),
	);
	await page.route('**/api/plugins/*/repositories/*/refresh', async (route) => {
		const gate = hold;
		if (gate) {
			gate.entered();
			await gate.release;
		}
		await route.fulfill({ status: gate?.status ?? 204 });
	});
	await page.route('**/api/plugins/*/plugins', (route) => {
		catalogReads++;
		return route.fulfill({
			json: {
				items: description
					? [
							{
								id: pluginId,
								versions: [
									{
										repositoryId,
										distributions: [],
										package: {
											name: pluginId,
											displayName: 'Catalog fixture',
											description,
											version: '1.0.0',
											type: 'module',
											peerDependencies: { 'nexus-terminal': '^' + hostVersion },
											nexus: { kind: 'application', entry: { frontend: 'index.js' } },
										},
									},
								],
							},
						]
					: [],
			},
		});
	});
	await page.goto('/');
	const launcher = page.getByRole('button', { name: 'Plugin Marketplace', exact: true });
	const market = page.getByRole('region', { name: 'Plugin Marketplace', exact: true });
	const close = market.getByRole('button', { name: 'Close application', exact: true });
	const refresh = market.getByRole('button', { name: 'Refresh', exact: true });
	const loading = market.getByRole('status', { name: 'Loading repositories…', exact: true });
	await launcher.click();
	await expect(market.getByText(description, { exact: true })).toBeVisible();
	await close.click();
	await expect(market).toHaveCount(0);
	const previousReads = catalogReads;
	const started = Promise.withResolvers<void>();
	const update = Promise.withResolvers<void>();
	hold = { entered: started.resolve, release: update.promise, status: 204 };
	try {
		await launcher.click();
		await started.promise;
		await expect(market.getByText('Cached description', { exact: true })).toBeVisible();
		await expect(loading).toHaveCount(0);
		await expect(refresh).toBeEnabled();
		expect(catalogReads).toBe(previousReads);
		description = 'Updated description';
	} finally {
		update.resolve();
	}
	await expect(market.getByText('Updated description', { exact: true })).toBeVisible();
	expect(catalogReads).toBe(previousReads + 1);

	const retryStarted = Promise.withResolvers<void>();
	const fail = Promise.withResolvers<void>();
	hold = { entered: retryStarted.resolve, release: fail.promise, status: 503 };
	description = '';
	try {
		await refresh.click();
		await retryStarted.promise;
		await expect(refresh).toBeDisabled();
		await expect(market.getByText('Updated description', { exact: true })).toBeVisible();
		await expect(loading).toHaveCount(0);
	} finally {
		fail.resolve();
	}
	await expect(refresh).toBeEnabled();
	await expect(market.getByText('Updated description', { exact: true })).toBeVisible();
	expect(catalogReads).toBe(previousReads + 1);
	await expect(market.getByText('The catalog could not be loaded. Refresh to try again.')).toHaveCount(0);

	hold = undefined;
	await refresh.click();
	await expect(market.getByText('No apps to discover yet', { exact: true })).toBeVisible();
});

test('发现仅显示未安装的应用和扩展', async ({ page, host: _host }) => {
	const repository = { id: randomUUID(), url: 'https://example.com/catalog.json', label: 'Catalog', official: true };
	const application = '@nexus-terminal/test';
	const viewerId = '@example/catalog-viewer';
	const extension = '@example/catalog-support';
	const installedExtension = '@example/catalog-gateway';
	const release = Promise.withResolvers<void>();
	let allInstalled = false;
	await page.route('**/api/plugins/*/repositories', (route) => route.fulfill({ json: { items: [repository] } }));
	await page.route('**/api/plugins/*/repositories/*/refresh', async (route) => {
		if (allInstalled) await release.promise;
		await route.fulfill({ status: 204 });
	});
	await page.route('**/api/plugins/*/plugins', (route) =>
		route.fulfill({
			json: {
				items: [
					{
						id: viewerId,
						name: 'Viewer',
						kind: 'application',
						entry: { frontend: 'index.js' },
					},
					{ id: application, name: 'Counter', kind: 'application', entry: { frontend: 'index.js' } },
					{ id: extension, name: 'Support', kind: 'extension', entry: { backend: 'index.js' } },
					{ id: installedExtension, name: 'Gateway', kind: 'extension', entry: { backend: 'index.js' } },
				].map(({ id, name, kind, entry }) => ({
					id,
					versions: [
						{
							repositoryId: repository.id,
							distributions: [],
							package: {
								name: id,
								displayName: name,
								description: name + ' description',
								version: '1.0.0',
								type: 'module',
								peerDependencies: { 'nexus-terminal': '^' + hostVersion },
								nexus: { kind, entry },
							},
						},
					],
				})),
			},
		}),
	);
	await page.route('**/api/plugins/*/manager/plugins', (route) =>
		route.fulfill({
			json: {
				items: [
					{ pluginId: application, displayName: 'Counter', kind: 'application', enabled: true },
					{ pluginId: installedExtension, displayName: 'Gateway', kind: 'extension', enabled: false },
					...(allInstalled
						? [
								{ pluginId: viewerId, displayName: 'Viewer', kind: 'application', enabled: true },
								{ pluginId: extension, displayName: 'Support', kind: 'extension', enabled: true },
							]
						: []),
				].map((item) => ({
					...item,
					version: '1.0.0',
					hasBackend: false,
					dependsOn: {},
					source: { kind: 'local' },
					runtime: null,
					issue: null,
				})),
			},
		}),
	);
	await page.goto('/');
	await page.getByRole('button', { name: 'Plugin Marketplace', exact: true }).click();
	const market = page.getByRole('region', { name: 'Plugin Marketplace', exact: true });
	const viewer = market.getByRole('button', { name: 'View Viewer', exact: true });
	const support = market.getByRole('button', { name: 'View Support', exact: true });
	await expect(viewer.locator('.catalog-card__head h3')).toHaveText('Viewer');
	await expect(viewer.locator('.catalog-card__description')).toHaveText('Viewer description');
	await expect(viewer.locator('.catalog-card__package')).toHaveText(viewerId);
	await expect(support.locator('.catalog-card__package')).toHaveText(extension);
	await expect(market.getByRole('button', { name: 'View Counter', exact: true })).toHaveCount(0);
	await expect(market.getByRole('button', { name: 'View Gateway', exact: true })).toHaveCount(0);
	await expect(market.getByRole('combobox', { name: 'Installation status' })).toHaveCount(0);
	await market.getByRole('button', { name: 'Search', exact: true }).click();
	await market.getByRole('searchbox').fill('Support');
	await expect(market.locator('.catalog-section')).toHaveCount(1);
	await expect(support).toBeVisible();
	await market.getByRole('searchbox').fill('Counter');
	await expect(market.locator('.catalog-section')).toHaveCount(0);
	await expect(market.getByText('No matching plugins', { exact: true })).toBeVisible();
	await market.getByRole('button', { name: 'Manage installed plugins', exact: true }).click();
	await expect(market.getByRole('button', { name: 'Manage Counter', exact: true })).toBeVisible();
	await expect(market.getByRole('button', { name: 'Manage Gateway', exact: true })).toBeVisible();

	allInstalled = true;
	try {
		await page.reload();
		await page.getByRole('button', { name: 'Plugin Marketplace', exact: true }).click();
		await expect(market.locator('.catalog-section .ui-count')).toHaveText(['0', '0']);
		await expect(market.locator('.catalog-card')).toHaveCount(0);
	} finally {
		release.resolve();
	}
	const applications = market.locator('.catalog-section[data-kind="application"]');
	const extensions = market.locator('.catalog-section[data-kind="extension"]');
	await expect(applications.getByText('No apps to discover yet', { exact: true })).toBeVisible();
	await expect(extensions.getByText('No plugins to discover yet', { exact: true })).toBeVisible();
	await expect(market.locator('.catalog-section .ui-count')).toHaveText(['0', '0']);
	const count = extensions.locator('.ui-count');
	await expect(count).toHaveCSS('font-size', '12px');
	await expect(count).toHaveCSS('border-radius', '6px');
	const headingBounds = (await extensions.locator('h2').boundingBox())!;
	const countBounds = (await count.boundingBox())!;
	expect(countBounds.x + countBounds.width).toBeCloseTo(headingBounds.x + headingBounds.width, 0);
});

test('刷新显示可更新版本，确认版本变更后开始更新', async ({ page, host }) => {
	const pluginId = '@nexus-terminal/test';
	const installedVersion = '0.0.1-dev.3';
	const newVersion = '0.0.1-dev.4';
	const official = { id: randomUUID(), url: 'https://example.com/catalog.json', label: 'Official', official: true };
	const other = { id: randomUUID(), url: 'https://other.example.com/catalog.json', label: 'Other', official: false };
	const target = { kind: 'repository', repositoryId: official.id, pluginId, version: newVersion };
	const manifest = {
		name: pluginId,
		displayName: 'Counter',
		description: 'Count values and compare recent activity across all saved workspaces and connections.',
		type: 'module',
		peerDependencies: { 'nexus-terminal': '^' + hostVersion },
		nexus: { kind: 'application', entry: { frontend: 'index.js' } },
	};
	const installedDescription = 'Count values and compare recent activity in the installed release.';
	const betaDescription = 'Preview an unrelated future package.';
	let installed = installedVersion;
	let refreshed = 0;
	const installGate = Promise.withResolvers<void>();
	host.setPluginVersion(installedVersion);
	await page.route('**/api/plugins/*/repositories', (route) => route.fulfill({ json: { items: [official, other] } }));
	await page.route('**/api/plugins/*/repositories/*/refresh', (route) => {
		refreshed++;
		return route.fulfill({ status: 204 });
	});
	await page.route('**/api/plugins/*/plugins', (route) =>
		route.fulfill({
			json: {
				items: [
					{
						id: pluginId,
						versions: [
							{
								repositoryId: official.id,
								distributions: [],
								package: { ...manifest, version: refreshed > 1 ? newVersion : installedVersion },
							},
							{ repositoryId: other.id, package: { ...manifest, version: '2.0.0' }, distributions: [] },
							{
								repositoryId: other.id,
								package: { ...manifest, description: betaDescription, version: '2.0.0-beta.1' },
								distributions: [],
							},
						],
					},
				],
			},
		}),
	);
	await page.route('**/api/plugins/*/manager/plugins', (route) =>
		route.fulfill({
			json: {
				items: [
					{
						pluginId,
						version: installed,
						description: installed === newVersion ? manifest.description : installedDescription,
						kind: 'application',
						hasBackend: false,
						dependsOn: {},
						displayName: 'Counter',
						source: { ...target, version: installed },
						enabled: true,
						runtime: null,
						issue: null,
					},
				],
			},
		}),
	);
	await page.route('**/api/plugins/*/manager/install-plan', (route) => {
		expect(route.request().postDataJSON()).toEqual(target);
		return route.fulfill({
			json: {
				target,
				revision: 'a'.repeat(64),
				blockers: [],
				steps: [
					{
						package: { ...manifest, version: newVersion },
						source: target,
						action: 'update',
						enabled: true,
						previous: {
							source: { ...target, version: installedVersion },
							version: installedVersion,
							enabled: true,
							revision: 'a'.repeat(64),
						},
					},
				],
			},
		});
	});
	await page.route('**/api/plugins/*/manager/install', async (route) => {
		const { observationId, ...submitted } = route.request().postDataJSON();
		expect(submitted).toEqual({ target, revision: 'a'.repeat(64) });
		await installGate.promise;
		installed = newVersion;
		host.setPluginVersion(newVersion);
		return route.fulfill({
			status: 202,
			json: {
				id: randomUUID(),
				observationId,
				change: { action: 'install', pluginId, target, revision: 'a'.repeat(64) },
				state: 'succeeded',
				createdAt: new Date().toISOString(),
				committed: true,
				completedPackages: [pluginId],
			},
		});
	});

	await page.goto('/');
	await page.getByRole('button', { name: 'Plugin Marketplace', exact: true }).click();
	const market = page.getByRole('region', { name: 'Plugin Marketplace', exact: true });
	await expect(market.getByText('No apps to discover yet', { exact: true })).toBeVisible();
	await expect(market.getByText('No plugins to discover yet', { exact: true })).toBeVisible();
	await expect.poll(() => refreshed).toBe(1);
	await market.getByRole('button', { name: 'Manage installed plugins', exact: true }).click();
	await expect(market.getByRole('button', { name: 'Manage Counter', exact: true })).toBeVisible();
	await market.getByRole('button', { name: 'Refresh', exact: true }).click();

	const card = market
		.getByRole('article')
		.filter({ has: page.getByRole('button', { name: 'Manage Counter', exact: true }) });
	const update = card.getByRole('button', { name: `Update Counter to ${newVersion}` });
	const open = card.getByRole('button', { name: 'Open Counter', exact: true });
	const status = card.getByRole('status');
	const description = card.locator('.installed-card__description');
	const viewport = page.viewportSize()!;
	const version = card.locator('.installed-card__version');
	const widths = [viewport.width, 390, 320];

	const manage = card.getByRole('button', { name: 'Manage Counter', exact: true });

	const actionWidthsMatch = () =>
		open.or(manage).evaluateAll((buttons) => {
			const widths = buttons.map((button) => button.getBoundingClientRect().width);
			// Equal grid tracks can differ by one Chromium layout unit at fractional card widths.
			return widths.length === 2 && widths[0] > 0 && Math.abs(widths[0] - widths[1]) <= 1 / 64;
		});

	await expect(card.getByRole('heading', { name: 'Counter', exact: true })).toBeVisible();
	await expect(version).toHaveText('v' + installedVersion);
	await expect(description).toHaveText(installedDescription);
	await expect(card).toHaveAttribute('data-status', 'available');
	await expect(status).toHaveCount(0);
	await expect(card.locator('.installed-card__release').getByRole('button')).toHaveAccessibleName(
		'Update Counter to ' + newVersion,
	);
	for (const width of widths) {
		await page.setViewportSize({ width, height: viewport.height });
		await expect(update).toBeVisible();
		await expect.poll(() => version.evaluate((element) => element.scrollWidth - element.clientWidth)).toBe(0);
		await expect.poll(actionWidthsMatch).toBe(true);
	}
	await page.setViewportSize(viewport);
	await update.click();
	const preview = page.getByRole('dialog', { name: 'Upgrade preview', exact: true });
	const versions = preview.getByRole('table', { name: 'Version change', exact: true });
	await expect(versions.getByText('v' + installedVersion, { exact: true })).toBeVisible();
	await expect(versions.getByText('v' + newVersion, { exact: true })).toBeVisible();
	expect(installed).toBe(installedVersion);
	const clockStart = Date.now();
	await page.clock.install({ time: clockStart });
	await page.clock.pauseAt(clockStart + 1000);
	const plan = page.getByRole('dialog', { name: 'Plugin installation', exact: true });
	const started = page.waitForRequest((request) => new URL(request.url()).pathname.endsWith('/manager/install'));
	try {
		await preview
			.getByRole('button', { name: `Update to ${newVersion}`, exact: true })
			.evaluate((button: HTMLButtonElement) => button.click());
		await started;
		await expect(plan.getByRole('button', { name: 'Update', exact: true })).toHaveAttribute('aria-busy', 'true');
		await expect(plan.getByRole('button', { name: 'Close', exact: true })).toBeEnabled();
		await expect(plan.locator('.impact-placeholder')).toHaveCount(0);
		await expect(plan.locator('[aria-current="step"]')).toHaveText(/Resolve dependencies/u);
		installGate.resolve();
		await expect(plan.locator('[aria-current="step"]')).toHaveText(/Check configuration/u);
	} finally {
		installGate.resolve();
		await page.clock.resume();
	}
	await plan.getByRole('button', { name: 'Done', exact: true }).click();
	await expect(version).toHaveText('v' + newVersion);
	await expect(description).toHaveText(manifest.description);
	await expect(update).toHaveCount(0);
	await expect(open).toBeEnabled();
	await expect(status).toHaveCount(0);
	for (const width of widths) {
		await page.setViewportSize({ width, height: viewport.height });
		await expect.poll(actionWidthsMatch).toBe(true);
	}
});

test('市场卡片恢复本地化介绍，详情按来源和版本预览依赖计划', async ({ page, host }) => {
	const pluginId = '@test/remote-tools';
	const sourceId = '123e4567-e89b-42d3-a456-426614174000';
	const alternateId = '123e4567-e89b-42d3-a456-426614174001';
	const manifest = {
		name: pluginId,
		version: '1.1.0',
		description: 'Manage remote files and processes.',
		type: 'module',
		peerDependencies: { 'nexus-terminal': '^' + hostVersion },
		nexus: {
			kind: 'extension',
			icon: 'wrench',
			entry: { backend: 'native/backend.so' },
			dependsOn: { '@test/ssh': '^2.0.0', '@test/file-transfer-helper-with-long-package-name': '~1.2.0' },
			i18n: { zh: { description: '管理远程文件和进程。' } },
		},
	} as const;
	const repositories = [
		{ id: sourceId, label: 'First source', url: 'https://one.example/catalog.json', official: false },
		{ id: alternateId, label: 'Second source', url: 'https://two.example/catalog.json', official: false },
	] as const;
	const versions = repositories.map(({ id, url }) => ({
		package: manifest,
		repositoryId: id,
		distributions: [
			{
				tarball: new URL(`remote-tools-${manifest.version}.tgz`, url).href,
				platform: { os: 'linux', arch: 'amd64', libc: 'glibc', abi: '1' },
				integrity: 'sha256-' + Buffer.alloc(32).toString('base64'),
			},
		],
	}));

	let activeRepositories: readonly { id: string; label: string; url: string; official: boolean }[] = repositories;
	await page.route('**/api/plugins/*/repositories', async (route) => {
		if (route.request().method() === 'POST') {
			expect(route.request().postDataJSON()).toEqual({ url: 'https://three.example/catalog.json' });
			const item = {
				id: '123e4567-e89b-42d3-a456-426614174002',
				label: 'Third source',
				url: 'https://three.example/catalog.json',
				official: false,
			} as const;
			activeRepositories = [...activeRepositories, item];
			await route.fulfill({ status: 201, json: item });
		} else await route.fulfill({ json: { items: activeRepositories } });
	});
	await page.route('**/api/plugins/*/plugins', (route) =>
		route.fulfill({
			json: {
				items: [
					{
						id: pluginId,
						versions,
					},
				],
			},
		}),
	);
	await page.route('**/api/plugins/*/manager/install-plan', async (route) => {
		const source = { kind: 'repository', pluginId, version: manifest.version, repositoryId: alternateId };
		expect(route.request().postDataJSON()).toEqual(source);
		await route.fulfill({
			json: {
				target: source,
				revision: '0'.repeat(64),
				blockers: [],
				steps: [
					{
						package: manifest,
						action: 'install',
						enabled: true,
						source,
						repository: repositories[1],
						distribution: versions[1].distributions[0],
					},
				],
			},
		});
	});

	let accepted = false;
	await page.route('**/api/plugins/*/manager/install', async (route) => {
		const { observationId, ...submitted } = route.request().postDataJSON();
		expect(submitted).toEqual({
			target: { kind: 'repository', pluginId, version: manifest.version, repositoryId: alternateId },
			revision: '0'.repeat(64),
		});
		accepted = true;
		await route.fulfill({
			status: 202,
			json: {
				id: crypto.randomUUID(),
				observationId,
				change: { action: 'install', pluginId, target: submitted.target, revision: submitted.revision },
				state: 'succeeded',
				createdAt: new Date().toISOString(),
				finishedAt: new Date().toISOString(),
				committed: true,
			},
		});
	});
	await page.route('**/api/plugins/*/manager/plugins', (route) =>
		route.fulfill({
			json: {
				items: accepted
					? [
							{
								pluginId,
								version: manifest.version,
								kind: manifest.nexus.kind,
								hasBackend: true,
								dependsOn: {},
								source: {
									kind: 'repository',
									repositoryId: alternateId,
									pluginId,
									version: manifest.version,
								},
								enabled: true,
								issue: null,
								runtime: {
									pluginId,
									version: manifest.version,
									runtime: 'running',
									readiness: { state: 'ready' },
									issues: [],
								},
							},
						]
					: [],
			},
		}),
	);
	await page.route('**/api/plugins/*/manager/retained-data', (route) => route.fulfill({ json: { items: [] } }));
	await page.route('**/api/plugins/*/manager/install-attempts', (route) => route.fulfill({ json: { items: [] } }));

	await page.goto('/');
	await page.getByRole('button', { name: 'Settings', exact: true }).click();
	await page.getByRole('combobox', { name: 'Language' }).click();
	await page.getByRole('option', { name: '简体中文' }).click();
	await page.getByRole('region', { name: '设置' }).getByRole('button', { name: '关闭应用' }).click();

	await page.getByRole('button', { name: '插件市场', exact: true }).click();
	const market = page.getByRole('region', { name: '插件市场' });
	const card = market.getByRole('button', { name: '查看 Remote Tools' });
	await expect(card.getByText('管理远程文件和进程。')).toBeVisible();
	await expect(card.locator('.catalog-card__art svg.lucide-wrench')).toBeVisible();
	await market.getByRole('button', { name: '搜索', exact: true }).click();
	const marketplaceSearch = market.getByRole('searchbox');
	await expect(marketplaceSearch).toHaveAttribute('id', /\S/u);
	await expect(marketplaceSearch).toHaveAccessibleName(/\S/u);
	await marketplaceSearch.fill('不存在');
	await expect(card).toHaveCount(0);
	await expect(market.getByText('没有匹配的插件', { exact: true })).toHaveCount(1);
	await expect(market.getByText('没有匹配的日志')).toHaveCount(0);
	await marketplaceSearch.fill('远程文件');
	await card.click();
	const details = page.getByRole('dialog', { name: '插件详情' });
	await expect(details.getByText('管理远程文件和进程。')).toBeVisible();
	await expect(details.locator('svg.lucide-wrench')).toBeVisible();
	const type = (await details.getByRole('combobox', { name: '类型', exact: true }).boundingBox())!;
	const version = details.getByRole('combobox', { name: '版本', exact: true });
	const versionBounds = (await version.boundingBox())!;
	expect(versionBounds.x).toBe(type.x);
	expect(versionBounds.width).toBe(type.width);
	expect(versionBounds.y).toBeGreaterThan(type.y + type.height);
	await version.click();
	await page.getByRole('option', { name: '1.1.0 · Second source' }).click();
	const dependenciesButton = details.getByRole('button', { name: '查看依赖', exact: true });
	await dependenciesButton.click();
	const dependencies = page.getByRole('dialog', { name: '依赖详情', exact: true });
	await expect(dependencies.getByText(manifest.version, { exact: true })).toBeVisible();
	await expect(
		dependencies.getByText('@test/file-transfer-helper-with-long-package-name', { exact: true }),
	).toBeVisible();
	await expect(dependencies.getByText('^2.0.0', { exact: true })).toBeVisible();
	await expect(dependencies.getByRole('heading', { name: '共享包依赖' })).toBeVisible();
	const viewport = page.viewportSize()!;
	await page.setViewportSize({ width: 320, height: 360 });
	const dependencyBody = dependencies.locator(
		'[data-ui-part="dialog-body"] [data-ui-scroll-viewport], [data-ui-part="dialog-body"][data-scrollbar="hidden"]',
	);
	await expect.poll(() => dependencyBody.evaluate((element) => element.scrollWidth - element.clientWidth)).toBe(0);
	await expect
		.poll(() => dependencyBody.evaluate((element) => element.scrollHeight > element.clientHeight))
		.toBe(true);
	await dependencies.getByRole('button', { name: '关闭', exact: true }).click();
	await expect(dependencies).toBeHidden();
	await expect(dependenciesButton).toBeFocused();
	await page.setViewportSize(viewport);
	await details.getByRole('button', { name: '安装', exact: true }).click();
	const installation = page.getByRole('dialog', { name: '插件安装' });
	await expect(installation.getByRole('alert')).toContainText('原生代码将以 Nexus 宿主的权限运行');
	await expect(installation.getByRole('alert')).toContainText('two.example');
	expect(accepted).toBe(false);
	await installation.getByRole('button', { name: '确认安装', exact: true }).click();
	await installation.getByRole('button', { name: '完成', exact: true }).click();
	await expect(market.getByRole('button', { name: '管理已安装插件' })).toHaveAttribute('aria-pressed', 'true');
	await expect(market.getByRole('button', { name: '管理Remote Tools', exact: true })).toBeVisible();
	await expect(page.locator('[data-ui="toast"]').getByText(`已完成 ${pluginId} 的操作。`)).toBeVisible();
	await market.getByRole('button', { name: '发现', exact: true }).click();
	await expect(card).toHaveCount(0);
	await market.getByRole('button', { name: '管理已安装插件', exact: true }).click();

	const cleanup = market.getByText('重启 Nexus 可释放空间', { exact: true });
	await expect(cleanup).toHaveCount(0);
	host.setRestartRequired(true);
	await expect(cleanup).toBeVisible();
	host.setRestartRequired(false);
	await expect(cleanup).toHaveCount(0);
	const repositoriesSection = market.getByRole('region', { name: '插件仓库' });
	await page.setViewportSize({ width: 320, height: 740 });
	const repositoryURL = repositoriesSection.getByRole('textbox', { name: '仓库目录地址' });
	const addRepository = repositoryURL.locator('..').getByRole('button', { name: '添加仓库', exact: true });
	await repositoryURL.fill('https://three.example/catalog.json');
	await expect(addRepository).toHaveText('');
	await addRepository.click();
	const thirdRepository = repositoriesSection.getByRole('listitem').filter({ hasText: 'Third source' });
	await expect(thirdRepository).toBeVisible();
	await expect(repositoryURL).toHaveValue('');
	const address = thirdRepository.getByRole('group', { name: 'https://three.example/catalog.json', exact: true });
	await expect(address).toBeVisible();
	await expect(address).toHaveText('three.example/catalog.json');
	await expect(thirdRepository.getByRole('button')).toHaveCount(2);
	const more = thirdRepository.getByRole('button', { name: 'Third source 的更多操作', exact: true });
	const releaseRefresh = Promise.withResolvers<void>();
	await page.route('**/api/plugins/*/repositories/*/refresh', async (route) => {
		await releaseRefresh.promise;
		await route.fulfill({ status: 204 });
	});
	const refreshButton = thirdRepository.getByRole('button', { name: '刷新 Third source' });
	try {
		await refreshButton.click();
		await expect(refreshButton).toHaveAttribute('aria-busy', 'true');
		await expect(more).toBeDisabled();
	} finally {
		releaseRefresh.resolve();
	}
	await expect(refreshButton).toBeEnabled();
	await more.click();
	const menu = page.getByRole('menu');
	await expect(menu.getByRole('menuitem', { name: '复制仓库地址', exact: true })).toBeEnabled();
	await expect(menu.getByRole('menuitem', { name: '移除仓库', exact: true })).toBeEnabled();
	await menu.getByRole('menuitem', { name: '编辑仓库', exact: true }).click();
	await expect(page.getByRole('dialog', { name: '编辑仓库' })).toBeVisible();
});

test('插件详情转入已安装管理后，关闭对话框将焦点交给已安装卡片', async ({ page, host }) => {
	const pluginId = '@example/remote-tools';
	const version = '1.0.0';
	const repositoryId = randomUUID();
	const target = { kind: 'repository', repositoryId, pluginId, version } as const;
	const manifest = {
		name: pluginId,
		displayName: 'Remote Tools',
		description: 'Manage remote files and processes.',
		version,
		type: 'module',
		peerDependencies: { 'nexus-terminal': '^' + hostVersion },
		nexus: { kind: 'application', entry: { frontend: 'index.js' } },
	};
	let installed = false;
	await page.route('**/api/plugins/*/plugins', (route) =>
		route.fulfill({
			json: { items: [{ id: pluginId, versions: [{ repositoryId, package: manifest, distributions: [] }] }] },
		}),
	);
	await page.route(installedPluginsPath, (route) =>
		route.fulfill({
			json: {
				items: installed
					? [
							{
								pluginId,
								version,
								displayName: manifest.displayName,
								kind: 'application',
								hasBackend: false,
								dependsOn: {},
								source: target,
								enabled: true,
								issue: null,
								runtime: null,
							},
						]
					: [],
			},
		}),
	);
	await page.goto('/');
	await page.getByRole('button', { name: 'Plugin Marketplace', exact: true }).click();
	await page.getByRole('button', { name: 'View Remote Tools', exact: true }).press('Enter');
	const details = page.getByRole('dialog', { name: 'Plugin details', exact: true });
	await expect(details).toBeVisible();
	await expect(details.getByText(manifest.description, { exact: true })).toBeVisible();
	installed = true;
	host.setOperations([
		{
			id: randomUUID(),
			change: { action: 'install', pluginId, target, revision: 'a'.repeat(64) },
			state: 'succeeded',
			createdAt: new Date().toISOString(),
			committed: true,
			completedPackages: [pluginId],
		},
	]);
	await details.getByRole('button', { name: 'Manage installed plugin', exact: true }).press('Enter');
	const management = page.getByRole('dialog', { name: 'Manage installed plugin', exact: true });
	await expect(management).toBeVisible();
	await expect(management.getByText(manifest.description, { exact: true })).toHaveCount(0);
	await management.getByRole('button', { name: 'Close application', exact: true }).click();
	await expect(page.getByRole('button', { name: 'Manage Remote Tools', exact: true })).toBeFocused();
});

test('普通 HTTP 下应用窗口仍可运行 SDK 任务和宿主 HTTP 与 WS 请求', async ({ page, host: _host }) => {
	await page.addInitScript(() => {
		// Chromium 将测试用的回环地址视为安全源，模拟局域网 HTTP 缺失的原生方法。
		Object.defineProperty(crypto, 'randomUUID', { value: undefined });
		window.addEventListener(
			'nexus:test:background',
			() => document.documentElement.setAttribute('data-background-completed', ''),
			{ once: true },
		);
	});
	await page.route('**/api/plugins/*/items', (route) => route.fulfill({ body: 'fixture-http' }));
	await page.route('**/api/plugins/*/conflict', (route) =>
		route.fulfill({ status: 409, json: { type: 'about:blank', status: 409, code: 'TEST_PLUGIN_CONFLICT' } }),
	);
	await page.routeWebSocket('**/api/plugins/*/echo', (socket) => {
		socket.onMessage((message) => socket.send(message));
	});
	await page.goto('/?host-controls');
	await page.getByRole('button', { name: 'Counter', exact: true }).click();
	const application = page.getByRole('region', { name: 'Counter', exact: true });
	await application.getByRole('tab', { name: 'Two' }).click();
	await expect(application.getByRole('tab', { name: 'Two' })).toHaveAttribute('aria-selected', 'true');
	await expect(application.getByRole('tab', { name: 'Two' })).toHaveAttribute(
		'aria-description',
		'Marked for suspend',
	);
	await expect(application.locator(".window-tab[data-tone='info']")).toHaveCount(1);
	await expect(application.locator('.window-tabs__list')).toHaveCSS('flex-wrap', 'nowrap');
	await expect(application.getByRole('tab', { name: 'Two' })).toHaveCSS('font-size', '13px');
	await expect(application.getByRole('tab', { name: 'Two' })).toHaveCSS('line-height', '18px');

	await application.getByRole('button', { name: 'Close tab Two' }).click();
	await expect(application.getByRole('tab', { name: 'Two' })).toHaveCount(0);
	await application.getByRole('button', { name: 'Probe host' }).click();
	await expect(application.getByText('fixture-http · fixture-frame · 0,255')).toBeVisible();
	await expect(application.getByText('TEST_PLUGIN_CONFLICT')).toBeVisible();
	await expect(page.locator('html')).toHaveAttribute('data-background-completed', '');
	await application.getByRole('button', { name: 'Close application' }).click();
	await expect(application).toHaveCount(0);
});

test('手机窗口铺满视口，保留活动标签和两个窗口操作', async ({ page, host: _host }) => {
	await page.emulateMedia({ reducedMotion: 'reduce' });
	await page.setViewportSize({ width: 320, height: 740 });
	await page.goto('/?host-controls');
	await page.getByRole('button', { name: 'Counter', exact: true }).click();
	const app = page.getByRole('region', { name: 'Counter', exact: true });
	const surface = app.locator('.application-window__surface');
	await expect(surface).toHaveCSS('border-top-left-radius', '0px');
	const tab = app.getByRole('tab', { name: 'Two' });
	await tab.click();
	await expect(tab).toHaveAttribute('aria-selected', 'true');
	await expect(app.getByRole('button', { name: 'Close tab Two' })).toBeVisible();
	await expect(app.locator('.application-window__controls button')).toHaveCount(2);
	await expect(app.getByRole('button', { name: 'Maximize', exact: true })).toHaveCount(0);
});

test('缩放中的标题栏按布局距离滚动标签', async ({ page, host: _host }) => {
	await page.emulateMedia({ reducedMotion: 'reduce' });
	await page.goto('/?host-controls');
	await page.getByRole('button', { name: 'Counter', exact: true }).click();
	const tabs = page.getByRole('tablist', { name: 'Counter', exact: true });
	await tabs.evaluate((list: HTMLElement) => {
		list.style.maxWidth = '150px';
		list.style.transform = 'scaleX(.5)';
		list.style.transformOrigin = 'left';
		for (const tab of list.querySelectorAll<HTMLElement>('.window-tab')) tab.style.minWidth = '140px';
		list.scrollLeft = 0;
	});
	await dragFrom(page, tabs, -20, 0);
	await expect.poll(() => tabs.evaluate((list) => list.scrollLeft)).toBe(40);
});

test('关闭按钮在短暂等待时保留图标，持续等待时显示圆圈', async ({ page, host: _host }) => {
	await page.emulateMedia({ reducedMotion: 'reduce' });
	const started = Promise.withResolvers<void>();
	const finish = Promise.withResolvers<void>();
	await page.route('**/api/plugins/*/items', async (route) => {
		started.resolve();
		await finish.promise;
		await route.fulfill({ body: 'fixture-http' });
	});
	await page.route('**/api/plugins/*/conflict', (route) => route.fulfill({ json: {} }));
	await page.goto('/?host-controls');
	await page.getByRole('button', { name: 'Counter', exact: true }).click();
	const application = page.getByRole('region', { name: 'Counter', exact: true });
	const close = application.getByRole('button', { name: 'Close application', exact: true });
	const clockStart = Date.now();
	await page.clock.install({ time: clockStart });
	try {
		await application.getByRole('button', { name: 'Probe host' }).click();
		await started.promise;
		await page.clock.pauseAt(clockStart + 1000);
		await close.evaluate((button: HTMLElement) => button.click());
		await expect(close).toBeDisabled();
		await expect(close).toHaveAttribute('aria-busy', 'true');
		await page.clock.runFor(249);
		await expect(close).not.toHaveAttribute('data-loading-animation');
		await page.clock.runFor(1);
		await expect(close).toHaveAttribute('data-loading-animation', 'spinner');
		finish.resolve();
		await expect(application).toHaveCount(0);
	} finally {
		finish.resolve();
		await page.clock.resume();
	}
});

test('日志在 1×1 和 3×3 格位均可从默认封面打开', async ({ page, host: _host }) => {
	await page.setViewportSize({ width: 320, height: 740 });
	await page.addInitScript(() => {
		const size = Number(new URLSearchParams(location.search).get('log-size'));
		const layout = {
			pages: [{ id: 'home', tiles: [{ key: 'builtin:log', x: 0, y: 0, w: size, h: size }] }],
			hidden: [],
			current: 'home',
		};
		localStorage.setItem('nexus.desktop.pages', JSON.stringify({ compact: layout, medium: layout, wide: layout }));
	});

	for (const size of [1, 3]) {
		await page.goto('/?log-size=' + size);
		const tile = page.locator('[data-tile="builtin:log"]');
		await expect
			.poll(() =>
				tile.evaluate((element) => ['gs-w', 'gs-h'].map((name) => Number(element.getAttribute(name) ?? 1))),
			)
			.toEqual([size, size]);
		await tile.getByRole('button', { name: 'Logs', exact: true }).click();
		const window = page.getByRole('region', { name: 'Logs', exact: true });
		await expect(window.getByRole('heading', { name: 'Current browser session' })).toBeVisible();
		await window.getByRole('button', { name: 'Close application' }).click();
		await expect(window).toBeHidden();
	}
});

test('市场管理页展示内置应用，隐藏卡片后仍可打开和恢复显示', async ({ page, host: _host }) => {
	await page.goto('/');
	const tile = page.locator('[data-tile="builtin:log"]');
	await expect(tile.getByRole('button', { name: 'Logs', exact: true })).toBeVisible();
	await page.getByRole('button', { name: 'Plugin Marketplace', exact: true }).click();
	const market = page.getByRole('region', { name: 'Plugin Marketplace' });
	await market.getByRole('button', { name: 'Manage installed plugins' }).click();
	const builtinGroup = market.locator('.marketplace-installed-group').filter({
		has: page.getByRole('heading', { name: 'Built in', exact: true }),
	});
	await expect(builtinGroup.locator('.ui-count')).toHaveText('4');
	for (const name of ['Plugin Marketplace', 'Settings', 'Logs', 'Backup and Restore']) {
		const main = market.getByRole('button', { name: 'Manage ' + name, exact: true });
		const card = market
			.getByRole('article')
			.filter({ has: page.getByRole('button', { name: 'Manage ' + name, exact: true }) });
		await expect(main).toBeVisible();
		await expect(card.getByRole('status')).toHaveCount(0);
		await expect(card.getByText('v' + hostVersion, { exact: true })).toBeVisible();
		await expect(card.getByText('App', { exact: true })).toHaveCount(0);
		await expect(card.getByRole('switch')).toHaveCount(0);
		const open = card.getByRole('button', { name: 'Open ' + name, exact: true });
		await expect(open).toBeVisible();
	}

	await market.getByRole('button', { name: 'Search', exact: true }).click();
	await market.getByRole('searchbox').fill('Logs');
	await expect(market.getByRole('button', { name: 'Manage Settings' })).toHaveCount(0);
	await market.getByRole('button', { name: 'Manage Logs' }).click();
	const details = page.getByRole('dialog', { name: 'Logs' });
	await expect(details.getByRole('button', { name: 'Uninstall' })).toHaveCount(0);
	await expect(details.getByRole('button', { name: 'Open', exact: true })).toHaveCount(0);
	await expect(details.getByText('Version ' + hostVersion, { exact: true })).toHaveCSS('font-size', '12px');
	await expect(details.getByText('Frontend activity in this browser session', { exact: true })).toBeVisible();
	await details.getByRole('switch', { name: 'Show on desktop' }).click();
	await expect(tile).toHaveCount(0);
	await details.getByRole('button', { name: 'Close application' }).click();
	await expect(details).toHaveCount(0);
	await market.getByRole('button', { name: 'Open Logs', exact: true }).click();
	const logs = page.getByRole('region', { name: 'Logs', exact: true });
	await expect(logs).toBeVisible();
	await logs.getByRole('button', { name: 'Close application' }).click();

	await market.getByRole('button', { name: 'Manage Logs' }).click();
	await expect(details.getByRole('switch', { name: 'Show on desktop' })).not.toBeChecked();
	await details.getByRole('switch', { name: 'Show on desktop' }).click();
	await expect(tile).toHaveCount(1);
	await expect.poll(() => tile.evaluate((element) => Number(element.getAttribute('gs-w') ?? 1))).toBe(1);
});

test('点搜索图标和密码框边缘时焦点进入输入框', async ({ page, host: _host }) => {
	await page.goto('/');
	await page.getByRole('button', { name: 'Plugin Marketplace', exact: true }).click();
	const market = page.getByRole('region', { name: 'Plugin Marketplace', exact: true });
	const search = market.getByRole('searchbox');
	const searchField = search.locator('..');
	const refresh = market.getByRole('button', { name: 'Refresh', exact: true });
	const toggle = market.getByRole('button', { name: 'Search', exact: true });
	await expect(market).toBeFocused();
	await expect(search).toHaveCount(0);
	await toggle.click();
	await expect(search).toBeFocused();
	await refresh.focus();
	await expect(search).toHaveCSS('caret-color', 'rgba(0, 0, 0, 0)');
	await expect(searchField.locator('svg.lucide-search')).toHaveCount(0);
	await expect(market.locator('.marketplace-nav__item svg:visible')).toHaveCount(2);
	await search.click();
	await expect(search).toBeFocused();
	await page.keyboard.type('fixture');
	await expect(refresh).toBeEnabled();
	await page.keyboard.press('Tab');
	await expect(searchField.getByRole('button', { name: 'Clear search', exact: true })).toBeFocused();
	await page.keyboard.press('Tab');
	await expect(market.getByRole('button', { name: 'Close search', exact: true })).toBeFocused();
	await page.keyboard.press('Tab');
	await expect(refresh).toBeFocused();
	await expect(search).toHaveValue('fixture');
	await search.press('Escape');
	await expect(search).toHaveCount(0);
	await expect(toggle).toBeFocused();
	await expect(market).toBeVisible();
	await market.getByRole('button', { name: 'Close application' }).click();

	await page.getByRole('button', { name: 'Settings', exact: true }).click();
	await page.getByRole('button', { name: 'Account', exact: true }).click();
	await page.getByRole('button', { name: 'Change password', exact: true }).click();
	const dialog = page.getByRole('dialog', { name: 'Change password', exact: true });
	await dialog.getByLabel('New password', { exact: true }).focus();
	const password = dialog.getByLabel('Current password', { exact: true });
	const field = password.locator('..');
	await field.click({ position: { x: 5, y: 16 } });
	await expect(password).toBeFocused();
	await page.keyboard.type('fixture-only');
	await expect(password).toHaveAttribute('type', 'password');
	await expect(password).toHaveValue('fixture-only');
});

test('账户卡片与改密弹窗在宽窄屏对齐，确认密码后提交', async ({ page, host: _host }) => {
	const requests: unknown[] = [];
	const finish = Promise.withResolvers<void>();
	await page.route('**/api/auth/password', async (route) => {
		requests.push(route.request().postDataJSON());
		if (requests.length === 1) {
			await route.fulfill({
				status: 401,
				json: { type: 'about:blank', status: 401, code: 'AUTH_INVALID_CREDENTIALS' },
			});
			return;
		}
		await finish.promise;
		await route.fulfill({ json: {} });
	});
	await page.emulateMedia({ reducedMotion: 'reduce' });
	await page.setViewportSize({ width: 1440, height: 1000 });
	await page.goto('/');
	await page.getByRole('button', { name: 'Settings', exact: true }).click();
	await settingsWindow(page).getByRole('button', { name: 'Account', exact: true }).click();
	const account = page.getByRole('region', { name: 'Account', exact: true });
	const opener = account.getByRole('button', { name: 'Change password', exact: true });
	const dialog = page.getByRole('dialog', { name: 'Change password', exact: true });
	const current = dialog.getByLabel('Current password', { exact: true });
	const next = dialog.getByLabel('New password', { exact: true });
	const confirmation = dialog.getByLabel('Confirm new password', { exact: true });
	const close = dialog.locator('header').getByRole('button', { name: 'Close', exact: true });
	const cancel = dialog.getByRole('button', { name: 'Cancel', exact: true });
	const save = dialog.getByRole('button', { name: 'Save password', exact: true });
	await expect(account.getByText('test', { exact: true })).toBeVisible();

	for (const width of [1440, 320]) {
		await page.setViewportSize({ width, height: 800 });
		await expect(account.locator('input[type="password"]')).toHaveCount(0);
		await expect
			.poll(() =>
				account.evaluate((element) => {
					const identity = element.querySelector('.account-identity')!.getBoundingClientRect();
					const avatar = element.querySelector('.account-avatar')!.getBoundingClientRect();
					const username = element.querySelector('.account-username')!.getBoundingClientRect();
					const [edit, logout] = [...element.querySelectorAll('.account-actions button')].map((button) =>
						button.getBoundingClientRect(),
					);
					return (
						avatar.right < username.left &&
						Math.abs(avatar.left + username.right - identity.left - identity.right) < 2 &&
						Math.abs(avatar.top + avatar.bottom - username.top - username.bottom) < 2 &&
						identity.right < edit!.left &&
						Math.abs(identity.top + identity.bottom - edit!.top - logout!.bottom) < 2 &&
						Math.abs(edit!.width - logout!.width) < 1 &&
						Math.abs(edit!.left - logout!.left) < 1 &&
						edit!.bottom <= logout!.top
					);
				}),
			)
			.toBe(true);
		await opener.click();
		await expect(current).toBeFocused();
		await expect(close).toBeVisible();
		await expect(dialog).toHaveCSS('width', Math.min(408, width - 32) + 'px');
		await expect(confirmation).toHaveAttribute('autocomplete', 'new-password');
		await expect
			.poll(() =>
				dialog.evaluate((element) => {
					const fields = [...element.querySelectorAll('[data-ui="input"]')].map((field) =>
						field.getBoundingClientRect(),
					);
					const [cancel, save] = [...element.querySelectorAll('footer button')].map((button) =>
						button.getBoundingClientRect(),
					);
					return (
						fields.length === 3 &&
						fields.every(
							(field, index) =>
								Math.abs(field.left - fields[0]!.left) < 1 &&
								Math.abs(field.width - fields[0]!.width) < 1 &&
								(index === 0 || fields[index - 1]!.bottom < field.top),
						) &&
						Math.abs(cancel!.width - save!.width) < 1 &&
						Math.abs(cancel!.left - fields[0]!.left) < 1 &&
						Math.abs(save!.right - fields[0]!.right) < 1 &&
						fields[2]!.bottom < save!.top
					);
				}),
			)
			.toBe(true);
		await current.fill('discarded');
		await (width === 1440 ? close : cancel).click();
		await expect(dialog).toBeHidden();
		await expect(opener).toBeFocused();
	}

	await opener.click();
	await expect(current).toHaveValue('');
	await current.fill('wrong-fixture');
	await next.fill('new-fixture');
	await confirmation.fill('different-fixture');
	await confirmation.press('Tab');
	await expect(confirmation).toHaveAccessibleDescription('The new passwords do not match.');
	await expect(save).toBeDisabled();
	await dialog.locator('form').evaluate((form: HTMLFormElement) => form.requestSubmit());
	expect(requests).toHaveLength(0);

	await confirmation.fill('new-fixture');
	await save.click();
	await expect(page.getByText('The username or password is incorrect.', { exact: true })).toBeVisible();
	for (const field of [current, next, confirmation]) await expect(field).toHaveValue('');

	await current.fill('old-fixture');
	await next.fill('new-fixture');
	await confirmation.fill('new-fixture');
	try {
		await save.click();
		await expect(close).toBeDisabled();
		await expect(cancel).toBeDisabled();
		await page.keyboard.press('Escape');
		await expect(dialog).toBeVisible();
	} finally {
		finish.resolve();
	}
	await expect(dialog).toBeHidden();
	await expect(opener).toBeFocused();
	await expect(page.getByText('Password changed.', { exact: true })).toBeVisible();
	expect(requests).toEqual([
		{ currentPassword: 'wrong-fixture', newPassword: 'new-fixture' },
		{ currentPassword: 'old-fixture', newPassword: 'new-fixture' },
	]);
});

test('已安装卡片按清单区分应用与扩展，启用意图独立于运行状态', async ({ page, host }) => {
	const byId = (pluginId: string) => ({ pluginId, version: '0.0.1-dev.1' });

	const firstRequest = Promise.withResolvers<void>();
	const finishFirst = Promise.withResolvers<void>();
	let appEnabled = true;
	host.setPluginVersion('0.0.1-dev.1');
	await page.route('**/api/plugins/*/manager/plugins/*', async (route) => {
		const pluginId = decodeURIComponent(new URL(route.request().url()).pathname.split('/').at(-1)!);
		const { enabled, observationId, impactRevision } = route.request().postDataJSON();
		if (pluginId === '@nexus-terminal/test') {
			firstRequest.resolve();
			await finishFirst.promise;
			appEnabled = enabled;
		}
		const failed = pluginId === '@example/support';
		await route.fulfill({
			status: 202,
			json: {
				id: randomUUID(),
				observationId,
				change: { action: 'set-enabled', pluginId, enabled, impactRevision },
				state: failed ? 'failed' : 'succeeded',
				...(failed && { error: 'MARKETPLACE_OPERATION_FAILED' }),
				createdAt: new Date().toISOString(),
				committed: true,
			},
		});
	});
	const releaseImpact = Promise.withResolvers<void>();
	let impactReads = 0;
	await page.route('**/api/plugins/*/manager/plugins/*/runtime-impact', async (route) => {
		const pluginId = decodeURIComponent(new URL(route.request().url()).pathname.split('/').at(-2)!);
		if (++impactReads === 1) {
			await releaseImpact.promise;
		} else if (impactReads === 2) {
			await route.fulfill({ status: 503 });
			return;
		}
		await route.fulfill({
			json: {
				...byId(pluginId),
				revision: 'a'.repeat(64),
				dependents: pluginId === '@nexus-terminal/test' ? ['@example/support'] : [],
			},
		});
	});
	await page.route('**/api/plugins/*/manager/plugins', (route) =>
		route.fulfill({
			json: {
				items: [
					{
						...byId('@nexus-terminal/test'),
						kind: 'application',
						icon: 'fingerprint',
						hasBackend: false,
						dependsOn: {},
						source: { kind: 'local' },
						enabled: appEnabled,
						runtime: null,
						issue: null,
					},
					{
						...byId('@example/support'),
						kind: 'extension',
						hasBackend: true,
						dependsOn: {},
						source: { kind: 'local' },
						enabled: true,
						runtime: {
							...byId('@example/support'),
							runtime: 'stopped',
							readiness: { state: 'pending' },
							issues: [{ code: 'PLUGIN_DEPENDENCY_NOT_READY', pluginId: '@example/provider' }],
						},
						issue: null,
					},
				],
			},
		}),
	);
	await page.goto('/');
	const launcher = page.getByRole('main').getByRole('button', { name: 'Counter', exact: true });
	await expect(launcher.locator('svg.lucide-fingerprint')).toBeVisible();
	await launcher.click();
	const counter = page.getByRole('region', { name: 'Counter', exact: true });
	await expect(counter.locator('.application-window__identity svg.lucide-fingerprint')).toBeVisible();
	await page.locator('.dock-reveal').evaluate((button: HTMLElement) => button.click());
	await expect(
		page.getByRole('button', { name: 'Switch to Counter' }).locator('svg.lucide-fingerprint'),
	).toBeVisible();
	await counter.getByRole('button', { name: 'Close application' }).click();
	await page.getByRole('button', { name: 'Plugin Marketplace', exact: true }).click();
	const market = page.getByRole('region', { name: 'Plugin Marketplace' });
	await market.getByRole('button', { name: 'Manage installed plugins' }).click();
	const application = market.locator('article').filter({ has: page.getByRole('button', { name: 'Manage Counter' }) });
	await expect(application).toHaveAttribute('data-status', 'available');
	await expect(application.getByRole('status')).toHaveCount(0);
	await expect(application.locator('.installed-card__art svg.lucide-fingerprint')).toBeVisible();
	await expect(application.locator('[title="0.0.1-dev.1"]')).toHaveText('v0.0.1-dev.1');
	await expect(application.getByRole('switch')).toHaveCount(0);
	await expect(application.getByText('App', { exact: true })).toHaveCount(0);
	await expect(application.getByRole('button', { name: 'Open Counter' })).toBeVisible();
	const extension = market.locator('article').filter({ has: page.getByRole('button', { name: 'Manage Support' }) });
	await expect(extension).toHaveAttribute('data-status', 'blocked');
	await expect(extension.getByRole('status')).toHaveCount(0);
	const cardWidth = await application.evaluate((card: HTMLElement) => card.offsetWidth);
	await expect.poll(() => extension.evaluate((card: HTMLElement) => card.offsetWidth)).toBe(cardWidth);
	await expect(extension.getByRole('switch')).toHaveCount(0);
	await expect(extension.getByText('Extension', { exact: true })).toHaveCount(0);
	await expect(extension.getByRole('button', { name: 'Open Support' })).toHaveCount(0);
	await expect(extension.getByText('@example/support', { exact: true })).toHaveCount(0);
	const manageSupport = extension.getByRole('button', { name: 'Manage Support', exact: true });
	await expect(manageSupport).toBeVisible();
	const extensionGroup = market.locator('.marketplace-installed-group[data-kind="extension"]');
	const extensionHeading = extensionGroup.getByRole('heading', { name: 'Extensions', exact: true });
	await expect(extensionHeading).toBeVisible();
	const toggleExtensions = extensionGroup.getByRole('button', { name: 'Extensions', exact: true });
	const extensionCount = toggleExtensions.locator('.ui-count');
	await expect(extensionCount).toHaveText('1');
	await expect(toggleExtensions).toHaveAccessibleDescription('1');
	await expect(toggleExtensions).toHaveAttribute('aria-expanded', 'true');
	await extensionHeading.getByText('Extensions', { exact: true }).click();
	await expect(toggleExtensions).toHaveAttribute('aria-expanded', 'false');
	await expect(extension).toBeHidden();
	await expect(application).toBeVisible();
	await toggleExtensions.press('Enter');
	await expect(extension).toBeVisible();
	await extensionCount.click();
	await expect(extension).toBeHidden();
	await toggleExtensions.press('Space');
	await expect(extension).toBeVisible();
	const details = page.getByRole('dialog', { name: 'Manage installed plugin', exact: true });
	const enable = details.getByRole('switch', { name: 'Enable plugin', exact: true });
	const close = details.getByRole('button', { name: 'Close application' });
	const status = application.getByRole('status');
	const initialCardHeight = await application.evaluate((card: HTMLElement) => card.offsetHeight);
	const initialMarketWidth = await market.evaluate((element) => element.clientWidth);

	try {
		await application.getByRole('button', { name: 'Manage Counter', exact: true }).click();
		await expect(details.getByRole('switch', { name: 'Show on desktop', exact: true })).toBeChecked();
		const target = details.locator('.marketplace-operation-target');
		await expect(target.getByRole('heading', { name: 'Counter', exact: true })).toBeVisible();
		await expect(target.locator('svg.lucide-fingerprint')).toBeVisible();
		await expect(target.getByText('v0.0.1-dev.1', { exact: true })).toBeVisible();
		await expect(details.locator('footer').getByRole('button')).toHaveText(['Uninstall']);
		await expectMarketplaceOperationLayout(details, 1);
		await expect(enable).toBeChecked();
		let submitted = false;
		void firstRequest.promise.then(() => (submitted = true));
		await enable.press('Space');
		const disable = page.getByRole('dialog', { name: 'Disable plugin?', exact: true });
		await expect(disable).toBeVisible();
		await expect(disable.getByText(/active or suspended sessions/)).toBeVisible();
		await expect(disable).toHaveCSS('width', '680px');
		const disableBefore = (await disable.boundingBox())!;
		expect(disableBefore.height).toBeLessThan(560);
		await expectMarketplaceOperationLayout(disable, 2);
		const disableImpact = disable.getByRole('region', { name: 'Affected plugins' });
		await expect(disableImpact.locator('.impact-viewport')).toHaveCSS('height', '88px');
		const impactBefore = (await disableImpact.boundingBox())!;
		const disableFooter = disable.locator('footer');
		let enlargedImpact: Awaited<ReturnType<typeof disableImpact.boundingBox>>;
		let enlargedFooter: Awaited<ReturnType<typeof disableFooter.boundingBox>>;
		try {
			const confirmDisable = disable.getByRole('button', { name: 'Confirm', exact: true });
			await expect(confirmDisable).toBeDisabled();
			await expect(confirmDisable).toHaveAttribute('aria-busy', 'true');
			await expect(disable.getByRole('button', { name: 'Cancel', exact: true })).toBeEnabled();
			await expect.poll(() => impactReads).toBe(1);
			await disable.getByRole('button', { name: 'Resize Disable plugin?', exact: true }).press('Shift+ArrowDown');
			await expect
				.poll(async () => (await disable.boundingBox())?.height)
				.toBeCloseTo(disableBefore.height + 48, 0);
			// 放大弹窗不扩展两行的固定影响区，读取完成后也不应挤动页脚。
			enlargedImpact = await disableImpact.boundingBox();
			enlargedFooter = await disableFooter.boundingBox();
			expect(enlargedImpact?.height).toBeCloseTo(impactBefore.height, 0);
		} finally {
			releaseImpact.resolve();
		}
		await expect(disableImpact.getByRole('listitem')).toHaveText(['@example/support']);
		expect(await disableImpact.boundingBox()).toEqual(enlargedImpact);
		expect(await disableFooter.boundingBox()).toEqual(enlargedFooter);
		await disable.getByRole('button', { name: 'Cancel', exact: true }).click();
		await expect(disable).toHaveCount(0);
		await expect(enable).toBeFocused();
		await expect(enable).toBeChecked();
		expect(submitted).toBe(false);
		await enable.press('Space');
		await expect(disable.getByRole('img', { name: 'The marketplace request failed.' })).toBeVisible();
		await expect(disable.getByText('The marketplace request failed.', { exact: true })).toHaveCount(0);
		const failureNotice = page
			.locator('[data-ui="toast"]')
			.getByText('The marketplace request failed.', { exact: true });
		await expect(failureNotice).toBeVisible();
		await page.keyboard.press('Escape');
		await expect(failureNotice).toHaveCount(0);
		await expect(disable.getByRole('button', { name: 'Retry', exact: true })).toBeEnabled();
		await expectMarketplaceOperationLayout(disable, 2);
		const viewport = page.viewportSize()!;
		await page.setViewportSize({ width: 320, height: 720 });
		await expect(disable).toHaveCSS('width', '288px');
		await expectMarketplaceOperationLayout(disable, 2);
		await page.setViewportSize(viewport);
		await disable.getByRole('button', { name: 'Retry', exact: true }).press('Enter');
		await expect(disable.getByText('@example/support', { exact: true })).toBeVisible();
		await expect(disable.getByRole('button', { name: 'Confirm', exact: true })).toBeFocused();
		await expectMarketplaceOperationLayout(disable, 2);
		await page.keyboard.press('Escape');
		await expect(disable).toHaveCount(0);
		await expect(enable).toBeChecked();
		await expect(enable).toBeFocused();
		expect(submitted).toBe(false);
		await enable.click();
		await disable.getByRole('button', { name: 'Confirm', exact: true }).click();
		await firstRequest.promise;
		await expect(disable.getByRole('button', { name: 'Confirm', exact: true })).toHaveAttribute(
			'aria-busy',
			'true',
		);
		await disable.getByRole('button', { name: 'Close', exact: true }).click();
		await expect(enable).toBeDisabled();
		await close.press('Enter');
		await manageSupport.click();
		await expect(enable).toBeEnabled();
		await expect(enable).toBeChecked();
		await expect(details.getByRole('switch', { name: 'Show on desktop', exact: true })).toHaveCount(0);
		const supportRequest = page.waitForRequest(
			(request) => request.method() === 'PATCH' && request.url().endsWith(encodeURIComponent('@example/support')),
		);
		await enable.click();
		await disable.getByRole('button', { name: 'Confirm', exact: true }).click();
		expect((await supportRequest).postDataJSON()).toMatchObject({ enabled: false, impactRevision: 'a'.repeat(64) });
		await close.press('Enter');
	} finally {
		finishFirst.resolve();
		releaseImpact.resolve();
	}

	await expect(application).toHaveAttribute('data-status', 'disabled');
	await expect(status).toHaveCount(0);
	await expect(application.getByRole('button', { name: 'Open Counter' })).toHaveCount(0);
	await expect.poll(() => market.evaluate((element) => element.clientWidth)).toBe(initialMarketWidth);
	expect(await application.evaluate((card: HTMLElement) => card.offsetHeight)).toBe(initialCardHeight);

	await expect(market.getByRole('heading', { name: 'Operations', exact: true })).toHaveCount(0);
	// The notification stack may overlap the title bar and intentionally pauses
	// while hovered. Close using the accessible keyboard action instead.
	await market.getByRole('button', { name: 'Close application' }).press('Enter');
	await expect(market).toHaveCount(0);
	await page.getByRole('button', { name: 'Logs', exact: true }).click();
	const logs = page.getByRole('region', { name: 'Logs', exact: true });
	const success = logs.locator('.log-row').filter({ hasText: 'Completed the operation for @nexus-terminal/test.' });
	const failure = logs.locator('.log-row').filter({ hasText: 'The marketplace operation failed.' });
	const logDetails = logs.locator('details[open]');
	await success.locator('summary').click();
	await expect(logDetails.locator('pre')).toContainText('"action": "set-enabled"');
	await expect(logDetails.locator('pre')).toContainText('"enabled": false');
	await expect(logDetails.locator('pre')).toContainText('"state": "succeeded"');
	await success.locator('summary').click();
	await expect(success.locator('summary')).toBeFocused();
	await failure.locator('summary').click();
	await expect(logDetails.locator('pre')).toContainText('"pluginId": "@example/support"');
	await expect(logDetails.locator('pre')).toContainText('"state": "failed"');
	await expect(logDetails.locator('pre')).toContainText('"committed": true');
});

test('卸载预览保持弹窗和页脚位置，取消后恢复键盘焦点', async ({ page, host }) => {
	await page.emulateMedia({ reducedMotion: 'reduce' });
	await page.setViewportSize({ width: 1280, height: 800 });
	const pluginId = '@nexus-terminal/test';
	const version = '0.0.1-dev.1';
	const requested = Promise.withResolvers<void>();
	const release = Promise.withResolvers<void>();
	let previews = 0;
	host.setPluginVersion(version);
	await page.route('**/api/plugins/*/manager/plugins', (route) =>
		route.fulfill({
			json: {
				items: [
					{
						pluginId,
						version,
						kind: 'application',
						hasBackend: false,
						dependsOn: {},
						source: { kind: 'local' },
						enabled: true,
						runtime: null,
						issue: null,
					},
				],
			},
		}),
	);
	await page.route('**/api/plugins/*/manager/plugins/*/uninstall-plan', async (route) => {
		previews++;
		requested.resolve();
		await release.promise;
		await route.fulfill({
			json: {
				pluginId,
				version,
				revision: 'a'.repeat(64),
				dependents: Array.from({ length: 12 }, (_, index) => '@example/dependent-' + index),
				required: false,
			},
		});
	});
	await page.goto('/');
	await page.getByRole('button', { name: 'Plugin Marketplace', exact: true }).click();
	const market = page.getByRole('region', { name: 'Plugin Marketplace' });
	await market.getByRole('button', { name: 'Manage installed plugins' }).click();
	await market.getByRole('button', { name: 'Manage Counter', exact: true }).click();
	const manage = page.getByRole('dialog', { name: 'Manage installed plugin', exact: true });
	const trigger = manage.getByRole('button', { name: 'Uninstall', exact: true });
	const dialog = page.getByRole('dialog', { name: 'Uninstall', exact: true });
	const cancel = dialog.getByRole('button', { name: 'Cancel', exact: true });
	const confirm = dialog.getByRole('button', { name: 'Confirm', exact: true });
	const clear = dialog.getByRole('switch', { name: 'Permanently clear plugin data' });
	const impact = dialog.getByRole('region', { name: 'Affected plugins' });

	const rects = (panel: Locator) => Promise.all([panel.boundingBox(), panel.locator('footer').boundingBox()]);

	await expect(trigger).toBeVisible();
	const centered = (await manage.boundingBox())!;
	expect(centered.width).toBe(680);
	expect(centered.height).toBeLessThan(560);
	await dragDialog(page, manage, -60, 30);
	const initial = await rects(manage);
	expect(initial[0]).toEqual({ ...centered, x: centered.x - 60, y: centered.y + 30 });
	await manage.evaluate((element) => element.setAttribute('data-test-uninstall-dialog', 'manage'));
	let pendingImpact: Awaited<ReturnType<typeof impact.boundingBox>>;
	let pendingClear: Awaited<ReturnType<typeof clear.boundingBox>>;
	try {
		await trigger.focus();
		await page.keyboard.press('Enter');
		await requested.promise;
		await expect(confirm).toHaveAttribute('aria-busy', 'true');
		await expect(confirm).toBeDisabled();
		await expect(clear).toBeEnabled();
		await expect(clear).toBeChecked();
		await expect(impact.locator('.impact-viewport')).toHaveCSS('height', '88px');
		pendingImpact = await impact.boundingBox();
		pendingClear = await clear.boundingBox();
		await expect(cancel).not.toHaveCSS('border-top-color', 'rgba(0, 0, 0, 0)');
		expect(await rects(dialog)).toEqual(initial);
		await page.keyboard.press('Enter');
		expect(previews).toBe(1);
	} finally {
		release.resolve();
	}
	await expect(confirm).toBeEnabled();
	expect(await impact.boundingBox()).toEqual(pendingImpact);
	expect(await clear.boundingBox()).toEqual(pendingClear);
	await expect(clear).toBeChecked();
	await expect(clear).toBeInViewport({ ratio: 1 });
	await expect(dialog).toHaveAttribute('data-test-uninstall-dialog', 'manage');
	expect(await rects(dialog)).toEqual(initial);
	const dependents = dialog.locator('.marketplace-operation-dependents').getByRole('listitem');
	await expect(dependents).toHaveText(Array.from({ length: 12 }, (_, index) => '@example/dependent-' + index));
	expect(
		await dependents.evaluateAll((items) => new Set(items.map((item) => item.getBoundingClientRect().top)).size),
	).toBe(12);
	await dependents.last().scrollIntoViewIfNeeded();
	await expect(dependents.last()).toBeInViewport({ ratio: 0.99 });
	await expect(cancel).toBeInViewport({ ratio: 1 });
	expect(await rects(dialog)).toEqual(initial);
	await clear.press('Space');
	await expect(clear).not.toBeChecked();
	await page.keyboard.press('Escape');
	await expect(dialog).toHaveCount(0);
	await expect(trigger).toBeFocused();
	expect(await rects(manage)).toEqual(initial);
	await page.keyboard.press('Enter');
	await expect(clear).toBeChecked();
	await cancel.click();
	await expect(dialog).toHaveCount(0);
	await expect(trigger).toBeFocused();
	expect(previews).toBe(2);
});

test('市场按清单显示插件名称，停用及刷新后仍随语言变化', async ({ page, host }) => {
	const pluginId = '@nexus-terminal/test';
	const version = '0.0.1-dev.1';
	let enabled = true;

	host.setPluginVersion(version);
	await page.route('**/api/plugins/*/manager/plugins', (route) =>
		route.fulfill({
			json: {
				items: [
					{
						pluginId,
						version,
						kind: 'application',
						hasBackend: false,
						dependsOn: {},
						displayName: 'Package name',
						localizedNames: { 'zh-CN': '清单名称' },
						source: { kind: 'local' },
						enabled,
						runtime: null,
						issue: null,
					},
				],
			},
		}),
	);
	await page.route('**/api/plugins/*/manager/plugins/*/runtime-impact', (route) =>
		route.fulfill({ json: { pluginId, version, revision: 'b'.repeat(64), dependents: [] } }),
	);
	await page.route('**/api/plugins/*/manager/plugins/' + encodeURIComponent(pluginId), async (route) => {
		const request = route.request().postDataJSON();
		enabled = request.enabled;
		host.setPluginVersion(enabled ? version : null);
		await route.fulfill({
			status: 202,
			json: {
				id: randomUUID(),
				observationId: request.observationId,
				change: { action: 'set-enabled', pluginId, enabled, impactRevision: request.impactRevision },
				state: 'succeeded',
				createdAt: new Date().toISOString(),
				committed: true,
			},
		});
	});

	await page.goto('/');
	await page.getByRole('button', { name: 'Settings', exact: true }).click();
	await page.getByRole('combobox', { name: 'Language' }).click();
	await page.getByRole('option', { name: '简体中文' }).click();
	await page.getByRole('region', { name: '设置', exact: true }).getByRole('button', { name: '关闭应用' }).click();

	const market = page.getByRole('region', { name: '插件市场', exact: true });
	const card = market
		.getByRole('article')
		.filter({ has: page.getByRole('button', { name: '管理清单名称', exact: true }) });

	await page.getByRole('button', { name: '插件市场', exact: true }).click();
	await market.getByRole('button', { name: '管理已安装插件', exact: true }).click();
	await expect(card.getByRole('button', { name: '打开清单名称' })).toBeVisible();
	await card.getByRole('button', { name: '管理清单名称', exact: true }).click();
	const details = page.getByRole('dialog', { name: '管理已安装插件', exact: true });
	const target = details.locator('.marketplace-operation-target');
	const packageName = target.getByText(pluginId, { exact: true });
	await expect(target.getByRole('heading', { name: '清单名称', exact: true })).toBeVisible();
	await expect(details.getByRole('status')).toHaveCount(0);
	await expect(target.getByText('v' + version, { exact: true })).toBeVisible();
	const viewport = page.viewportSize()!;
	await page.setViewportSize({ width: 320, height: 720 });
	await expect(details).toHaveAttribute('data-compact', 'true');
	await expect(details).toHaveCSS('width', '288px');
	await expect(packageName).toHaveAttribute('title', pluginId);
	await expect(packageName).toHaveCSS('white-space', 'nowrap');
	await expect(packageName).toHaveCSS('text-overflow', 'ellipsis');
	await expect(packageName).toHaveCSS('user-select', 'all');
	await expectMarketplaceOperationLayout(details, 1);
	await page.setViewportSize(viewport);
	await details.getByRole('switch', { name: '启用插件', exact: true }).click();
	await page
		.getByRole('dialog', { name: '停用插件？', exact: true })
		.getByRole('button', { name: '确认', exact: true })
		.click();
	const visibility = details.getByRole('switch', { name: '在桌面显示', exact: true });
	await expect(visibility).toBeDisabled();
	await expect(visibility).not.toBeChecked();
	await details.getByRole('button', { name: '关闭应用' }).press('Enter');
	await expect(card).toHaveAttribute('data-status', 'disabled');
	await expect(card.getByRole('status')).toHaveCount(0);
	await expect(card.getByRole('button', { name: '打开清单名称' })).toHaveCount(0);

	await page.reload();
	await page.getByRole('button', { name: '插件市场', exact: true }).click();
	await market.getByRole('button', { name: '管理已安装插件', exact: true }).click();
	await expect(card).toHaveAttribute('data-status', 'disabled');
	await expect(card.getByRole('status')).toHaveCount(0);
	await card.getByRole('button', { name: '管理清单名称', exact: true }).click();
	await expect(visibility).toBeDisabled();
	await expect(visibility).not.toBeChecked();
	await details.getByRole('button', { name: '关闭应用' }).press('Enter');

	await market.getByRole('button', { name: '关闭应用' }).click();
	await page.getByRole('button', { name: '设置', exact: true }).click();
	await page.getByRole('combobox', { name: '语言' }).click();
	await page.getByRole('option', { name: 'English', exact: true }).click();
	await page
		.getByRole('region', { name: 'Settings', exact: true })
		.getByRole('button', { name: 'Close application' })
		.click();
	await page.getByRole('button', { name: 'Plugin Marketplace', exact: true }).click();
	await page.getByRole('button', { name: 'Manage installed plugins', exact: true }).click();
	await expect(page.getByRole('button', { name: 'Manage Package name', exact: true })).toBeVisible();
});

for (const later of [false, true]) {
	test(`市场等待远程目录并从依赖解析推进到配置完成（稍后配置：${later}）`, async ({ page, host }) => {
		await page.emulateMedia({ reducedMotion: 'no-preference' });
		await page.setViewportSize({ width: 1280, height: 800 });
		const pluginId = '@nexus-terminal/test';
		const dependency = '@example/support';
		const version = '1.0.0';
		const repository = {
			id: randomUUID(),
			url: 'https://example.com/catalog.json',
			label: 'Official',
			official: true,
		};
		const target = { kind: 'repository', repositoryId: repository.id, pluginId, version };
		const manifest = { version, type: 'module', peerDependencies: { 'nexus-terminal': '^' + hostVersion } };
		const pack = {
			...manifest,
			name: pluginId,
			displayName: 'Counter',
			nexus: { kind: 'application', entry: { frontend: 'index.js' }, dependsOn: { [dependency]: '^1.0.0' } },
		};
		const support = {
			...manifest,
			name: dependency,
			displayName: 'Support',
			nexus: { kind: 'extension', entry: { frontend: 'index.js' } },
		};
		const catalogGate = Promise.withResolvers<void>();
		const planGate = Promise.withResolvers<void>();
		let installRequests = 0;
		let catalogReady = false;
		let installed = false;
		const runtime: PluginRuntimeInfo = {
			pluginId,
			version,
			runtime: 'running',
			readiness: {
				state: 'pending',
				reason: { code: 'PLUGIN_CONFIGURATION_REQUIRED', applicationId: 'counter' },
			},
			issues: [],
		};
		let operation: MarketplaceOperation = {
			id: randomUUID(),
			change: {
				action: 'install',
				pluginId,
				target: { ...target, kind: 'repository' },
				revision: 'a'.repeat(64),
			},
			state: 'running',
			createdAt: new Date().toISOString(),
			committed: false,
			step: { phase: 'download', pluginId: dependency },
		};
		await page.route('**/api/plugins/*/repositories', (route) => route.fulfill({ json: { items: [repository] } }));
		await page.route('**/api/plugins/*/repositories/*/refresh', async (route) => {
			await catalogGate.promise;
			catalogReady = true;
			await route.fulfill({ status: 204 });
		});
		await page.route('**/api/plugins/*/plugins', (route) =>
			route.fulfill({
				json: {
					items: catalogReady
						? [
								{
									id: pluginId,
									versions: [{ repositoryId: repository.id, package: pack, distributions: [] }],
								},
							]
						: [],
				},
			}),
		);
		await page.route('**/api/plugins/*/manager/install-plan', async (route) => {
			await planGate.promise;
			await route.fulfill({
				json: {
					target,
					revision: 'a'.repeat(64),
					steps: [
						{
							package: support,
							source: { ...target, pluginId: dependency },
							action: 'install',
							enabled: true,
						},
						{ package: pack, source: target, action: 'install', enabled: true },
					],
					blockers: [],
					affected: Array.from({ length: 8 }, (_, index) => `@example/affected-${index}`),
				},
			});
		});
		await page.route('**/api/plugins/*/manager/install', (route) => {
			installRequests++;
			operation = { ...operation, observationId: route.request().postDataJSON().observationId };
			return route.fulfill({ status: 202, json: operation });
		});
		await page.route('**/api/plugins/*/manager/plugins', (route) =>
			route.fulfill({
				json: {
					items: installed
						? [
								{
									pluginId: dependency,
									version,
									kind: 'extension',
									hasBackend: false,
									dependsOn: {},
									source: { kind: 'local' },
									enabled: true,
									runtime: null,
									issue: null,
								},
								{
									pluginId,
									version,
									kind: 'application',
									hasBackend: true,
									dependsOn: { [dependency]: '^1.0.0' },
									source: target,
									enabled: true,
									runtime,
									issue: null,
								},
							]
						: [],
				},
			}),
		);

		await page.goto('/');
		await page.getByRole('button', { name: 'Plugin Marketplace', exact: true }).click();
		const market = page.getByRole('region', { name: 'Plugin Marketplace', exact: true });
		try {
			const loading = market.getByRole('status', { name: 'Loading repositories…', exact: true });
			await expect(loading).toBeVisible();
			await expect(market.locator('.ui-loading-tiles__tile')).toHaveCount(4);
			const centered = await loading.evaluate((label) => {
				const content = label.getBoundingClientRect();
				const region = label.closest('.catalog-placeholder')!.getBoundingClientRect();
				return {
					x: content.left + content.width / 2 - (region.left + region.width / 2),
					y: content.top + content.height / 2 - (region.top + region.height / 2),
					height: region.height,
				};
			});
			expect(centered.x).toBeCloseTo(0, 0);
			expect(centered.y).toBeCloseTo(0, 0);
			expect(centered.height).toBeGreaterThan(132);
			await expect(market.locator('.catalog-section')).toHaveCount(0);
		} finally {
			catalogGate.resolve();
		}
		const viewCounter = market.getByRole('button', { name: 'View Counter' });
		await viewCounter.click();
		const pluginDetails = page.getByRole('dialog', { name: 'Plugin details', exact: true });
		if (!later) {
			const canceledRead = page.waitForRequest((request) =>
				new URL(request.url()).pathname.endsWith('/manager/install-plan'),
			);
			await pluginDetails.getByRole('button', { name: 'Install', exact: true }).click();
			await canceledRead;
			const pending = page.getByRole('dialog', { name: 'Plugin installation', exact: true });
			await pending.getByRole('button', { name: 'Cancel', exact: true }).click();
			await expect(pending).toHaveCount(0);
			expect(installRequests).toBe(0);
			await viewCounter.click();
		}
		await expect(pluginDetails).toHaveCSS('width', '680px');
		await expect(pluginDetails).toHaveCSS('height', '560px');
		await expect(pluginDetails.locator('.install-stages li')).toHaveCount(4);
		await expect(pluginDetails.locator('[aria-current="step"]')).toHaveAttribute('aria-label', 'Plugin details');
		if (later) {
			await dragDialog(page, pluginDetails, 40, 24);
			const resize = pluginDetails.getByRole('button', { name: 'Resize Plugin details', exact: true });
			await resize.press('Shift+ArrowRight');
			await resize.press('ArrowDown');
			await expect(pluginDetails).toHaveCSS('width', '728px');
			await expect(pluginDetails).toHaveCSS('height', '576px');
		}
		const detailBounds = await pluginDetails.boundingBox();
		const detailSteps = await pluginDetails.locator('.install-stages').boundingBox();
		const detailFooter = await pluginDetails.locator('footer').boundingBox();
		await pluginDetails.evaluate((element) => element.setAttribute('data-test-install-dialog', 'details'));
		const overlay = page.locator('[data-ui="dialog-overlay"]');
		await overlay.evaluate((element) => element.setAttribute('data-test-install-overlay', 'details'));
		await pluginDetails.getByRole('button', { name: 'Install', exact: true }).click();
		const dialog = page.getByRole('dialog', { name: 'Plugin installation' });
		const currentStage = dialog.locator('[aria-current="step"]');

		const layout = () =>
			dialog.evaluate((element) =>
				[element, ...element.querySelectorAll('.install-stages, [data-ui-part="dialog-footer"]')].map(
					(part) => {
						const { x, y, width, height } = part.getBoundingClientRect();
						return { x, y, width, height };
					},
				),
			);

		let initialLayout: Awaited<ReturnType<typeof layout>>;
		try {
			await expect(currentStage).toHaveText(/Resolve dependencies/u);
			await expect(dialog).toHaveAttribute('data-test-install-dialog', 'details');
			await expect(overlay).toHaveAttribute('data-test-install-overlay', 'details');
			await expect(dialog.locator('.install-stages li').first()).toHaveAttribute('data-state', 'complete');
			await expect(dialog.locator('.impact-placeholder')).toBeVisible();
			const installLayout = await layout();
			const centered = installLayout[0]!;
			expect(centered).toEqual(detailBounds);
			expect(installLayout[1]).toEqual(detailSteps);
			expect(installLayout[2]).toEqual(detailFooter);
			await dragDialog(page, dialog, 72, 38);
			initialLayout = await layout();
			expect(initialLayout[0]).toEqual({ ...centered, x: centered.x + 72, y: centered.y + 38 });
			const viewport = page.viewportSize()!;
			await page.setViewportSize({ width: 320, height: 360 });
			await expect(dialog.locator('.install-overview-frame')).toHaveCSS('position', 'static');
			await expect(dialog).toBeInViewport({ ratio: 1 });
			await expect(dialog.getByRole('button', { name: 'Cancel', exact: true })).toBeInViewport({ ratio: 1 });
			await expect(dialog.getByRole('button', { name: 'Install', exact: true })).toHaveAttribute(
				'aria-busy',
				'true',
			);
			expect(installRequests).toBe(0);
			await page.setViewportSize(viewport);
			await expect.poll(layout).toEqual(initialLayout);
		} finally {
			planGate.resolve();
		}

		await expect.poll(() => installRequests).toBe(1);
		const stageScroll = dialog.locator('.install-scroll > [data-ui-scroll-viewport]');
		await expect(currentStage).toHaveText(/Install packages/u);
		await expect(dialog.getByRole('button', { name: 'Close', exact: true })).toBeEnabled();
		await expect(dialog.getByRole('button', { name: 'Install', exact: true })).toHaveAttribute('aria-busy', 'true');
		expect(await stageScroll.evaluate((element) => element.scrollTop)).toBe(0);
		expect(await layout()).toEqual(initialLayout);
		const progress = dialog.locator('[data-ui="progress-row"]');
		await expect(progress.filter({ hasText: 'Support' })).toHaveAttribute('data-state', 'running');
		await expect(progress.filter({ hasText: 'Counter' })).toHaveAttribute('data-state', 'pending');
		await expect(progress.getByRole('img', { name: 'Installing', exact: true })).toHaveCount(1);
		await expect(progress.getByText(/^(Installing|Pending)$/u)).toHaveCount(0);
		operation = {
			...operation,
			committed: true,
			step: { phase: 'download', pluginId },
			completedPackages: [dependency],
		};
		host.setOperations([operation]);
		await expect(progress.filter({ hasText: 'Support' })).toHaveAttribute('data-state', 'succeeded');
		await expect(progress.filter({ hasText: 'Counter' })).toHaveAttribute('data-state', 'running');

		installed = true;
		host.setRuntime([runtime]);
		host.setOperations([{ ...operation, state: 'succeeded', completedPackages: [dependency, pluginId] }]);
		await expect(currentStage).toHaveText(/Check configuration/u);
		await expect(dialog.getByText('Review the configuration status of the installed plugins.')).toHaveCount(0);
		const viewPlan = dialog.getByRole('button', { name: 'View details', exact: true });
		await viewPlan.click();
		await expect(dialog.locator('.install-plan')).toBeVisible();
		const affected = dialog.getByRole('region', { name: 'Affected plugins', exact: true });
		await expect(affected.getByRole('listitem')).toHaveText(
			Array.from({ length: 8 }, (_, index) => `@example/affected-${index}`),
		);
		await dialog.getByRole('button', { name: 'Back', exact: true }).click();
		const openConfiguration = dialog.getByRole('button', { name: 'Open configuration' });
		await expect(dialog.getByRole('button', { name: 'Configure later' })).toBeVisible();
		expect(await layout()).toEqual(initialLayout);
		await openConfiguration.click();
		const configuration = page.getByRole('region', { name: 'Counter', exact: true });
		await expect(configuration).toBeVisible();
		await expect(dialog).toBeHidden();
		await expect(market.getByRole('button', { name: 'Installation progress' })).toHaveCount(0);
		await configuration.getByRole('button', { name: 'Close application' }).click();
		await expect(currentStage).toHaveText(/Check configuration/u);
		await expect(openConfiguration).toBeVisible();
		if (later) {
			await dialog.getByRole('button', { name: 'Configure later' }).click();
			await expect(dialog).toHaveCount(0);
			const pendingCard = market
				.locator('article')
				.filter({ has: page.getByRole('button', { name: 'Manage Counter' }) });
			await expect(pendingCard).toHaveAttribute('data-status', 'configuration');
			await expect(pendingCard.getByText('Enabled', { exact: true })).toHaveCount(0);
			for (const width of [390, 320]) {
				await page.setViewportSize({ width, height: 760 });
				await expect(pendingCard.getByRole('button', { name: 'Configure Counter', exact: true })).toBeVisible();
				await expect(pendingCard.locator('.installed-card__version')).toBeVisible();
				expect(await pendingCard.evaluate((card) => card.scrollWidth - card.clientWidth)).toBe(0);
			}
			await market.getByRole('button', { name: 'Search', exact: true }).click();
			await market.getByRole('searchbox').fill('nothing-matches-this');
			await expect(market.getByText('No matching plugins', { exact: true })).toHaveCount(1);
			await expect(
				market.getByRole('region', { name: 'Repositories' }).getByText('Official', { exact: true }),
			).toBeVisible();
			await market.getByRole('searchbox').fill('');
			await expect(pendingCard.getByRole('button')).toHaveCount(2);
			const manage = pendingCard.getByRole('button', { name: 'Manage Counter', exact: true });
			const configure = pendingCard.getByRole('button', { name: 'Configure Counter', exact: true });
			await expect(configure).toHaveCSS(
				'width',
				await manage.evaluate((button) => getComputedStyle(button).width),
			);
			await configure.click();
			await expect(configuration).toBeVisible();
			return;
		}
		await openConfiguration.click();
		await expect(configuration).toBeVisible();
		host.setRuntime([{ ...runtime, readiness: { state: 'ready' } }]);
		await configuration.getByRole('button', { name: 'Close application' }).click();
		await expect(dialog.getByRole('button', { name: 'Done', exact: true })).toBeVisible();
		await expect(dialog.getByText('Configuration is complete.', { exact: true })).toHaveCount(0);
		expect(await layout()).toEqual(initialLayout);
		await expect(dialog.getByRole('button', { name: 'Configure later' })).toHaveCount(0);
		await dialog.getByRole('button', { name: 'Done', exact: true }).click();
		await expect(dialog).toHaveCount(0);

		// The installed-list response still reports the earlier pending runtime.
		const card = market.locator('article').filter({ has: page.getByRole('button', { name: 'Manage Counter' }) });
		await expect(card).toHaveAttribute('data-status', 'available');
		await expect(card.getByRole('status')).toHaveCount(0);
		await card.getByRole('button', { name: 'Manage Counter' }).click();
		const details = page.getByRole('dialog', { name: 'Manage installed plugin', exact: true });
		await expect(details.getByRole('status')).toHaveCount(0);
		host.setRuntime([runtime]);
		await details.getByRole('button', { name: 'Close application' }).click();
		await expect(card).toHaveAttribute('data-status', 'configuration');
		await expect(card.getByRole('button', { name: 'Open Counter', exact: true })).toHaveCount(0);
		await card.getByRole('button', { name: 'Manage Counter', exact: true }).click();
		await expect(details.getByRole('button', { name: 'Configure', exact: true })).toBeVisible();
	});
}
