import { installedPluginsPath } from '../fixtures/builtin-api.js';
import { expect, test } from './plugin-host-fixture.js';
import manifest from '../fixtures/plugins/test/package.json' with { type: 'json' };

test('已安装页支持实时搜索应用与内置项，且无冗余数量角标', async ({ page, host: _host }) => {
	await page.route('**' + installedPluginsPath, (route) =>
		route.fulfill({
			json: {
				revision: 'initial',
				items: [
					{
						pluginId: manifest.name,
						version: manifest.version,
						kind: 'application',
						enabled: true,
						hasBackend: false,
						dependsOn: {},
						source: { kind: 'local' },
						runtime: null,
						issue: null,
					},
				],
			},
		}),
	);
	for (const [width, height] of [
		[1440, 900],
		[390, 844],
		[320, 568],
	]) {
		await page.setViewportSize({ width, height });
		await page.goto('/');
		await page.getByRole('button', { name: 'Plugin Marketplace', exact: true }).click();
		const market = page.getByRole('region', { name: 'Plugin Marketplace' });
		const installedTab = market.getByRole('button', { name: 'Manage installed plugins' });
		await expect(installedTab).toHaveText('Installed');
		await installedTab.click();
		const card = market.getByRole('button', { name: 'Manage Counter', exact: true });
		await expect(card).toBeVisible();
		const search = market.getByRole('searchbox');
		await search.fill('Counter');
		await expect(card).toBeVisible();
		await search.fill('Logs');
		await expect(market.getByRole('button', { name: 'Manage Logs', exact: true })).toBeVisible();
		await expect(card).toBeHidden();
		await search.clear();
		await expect(card).toBeVisible();
	}
});

test('发现行与窗口内详情的默认正式版本一致，同版本保留宿主的来源顺序', async ({ page, host: _host }) => {
	const id = '@test/mixed';
	const primary = '00000000-0000-4000-8000-000000000002';
	const other = '00000000-0000-4000-8000-000000000001';
	const versions = [
		[primary, '2.0.0-beta.1', 'Preview'],
		[primary, '1.0.0', 'Current'],
		[other, '1.0.0', 'Legacy'],
	].map(([repositoryId, version, displayName]) => ({
		repositoryId,
		distributions: [],
		package: {
			name: id,
			version,
			displayName,
			type: 'module',
			peerDependencies: { 'nexus-terminal': '>=0.0.1' },
			nexus: { kind: 'application', entry: { frontend: 'index.js' } },
		},
	}));
	await page.route('**/api/plugins/*/plugins', (route) => route.fulfill({ json: { items: [{ id, versions }] } }));
	await page.goto('/');
	await page.getByRole('button', { name: 'Plugin Marketplace', exact: true }).click();
	const market = page.getByRole('region', { name: 'Plugin Marketplace' });
	await expect(market.locator('.catalog-card__name')).toHaveText('Current');
	await market.getByRole('searchbox').fill('Current');
	await market.locator('.catalog-card').click();
	const versionSelect = market.getByRole('combobox', { name: 'Version' });
	await expect(versionSelect).toHaveText('v1.0.0 · ' + primary);
	await versionSelect.click();
	await expect(page.getByRole('option', { name: 'v1.0.0 · ' + other })).toBeVisible();
});

test('操作通知仍显示时可在三页签间切换和搜索', async ({ page, host: _host }) => {
	const repository = {
		id: '123e4567-e89b-42d3-a456-426614174002',
		label: 'Fixture',
		url: 'https://example.com/catalog.json',
		official: false,
	};
	await page.route('**/api/plugins/*/repositories', (route) =>
		route.request().method() === 'POST'
			? route.fulfill({ status: 201, json: repository })
			: route.fulfill({ json: { items: [] } }),
	);
	await page.emulateMedia({ reducedMotion: 'reduce' });
	await page.setViewportSize({ width: 320, height: 568 });
	await page.goto('/');
	await page.getByRole('button', { name: 'Plugin Marketplace', exact: true }).click();
	const market = page.getByRole('region', { name: 'Plugin Marketplace' });
	await market.getByRole('button', { name: 'Repositories' }).click();
	await market.getByRole('textbox', { name: 'Repository catalog URL' }).fill(repository.url);
	await market.getByRole('button', { name: 'Add repository' }).click();
	const notice = page.locator('[data-ui="toast"]').filter({ hasText: 'Repository updated.' });
	await expect(notice).toBeVisible();

	const discover = market.getByRole('button', { name: 'Discover', exact: true });
	await discover.click();
	await expect(discover).toHaveAttribute('aria-pressed', 'true');
	await page.setViewportSize({ width: 390, height: 844 });
	await expect(market.getByRole('searchbox')).toBeVisible();
	expect(await notice.isVisible()).toBe(true);
});

test('市场操作按钮沿用原始尺寸并支持键盘切换和返回', async ({ page, host: _host }) => {
	await page.emulateMedia({ reducedMotion: 'reduce' });
	await page.setViewportSize({ width: 1440, height: 900 });
	await page.goto('/');
	await page.getByRole('button', { name: 'Plugin Marketplace', exact: true }).click();
	const market = page.getByRole('region', { name: 'Plugin Marketplace', exact: true });
	const installed = market.getByRole('button', { name: 'Manage installed plugins' });
	await expect(installed).toHaveCSS('height', '30px');
	await installed.click();
	await installed.press('ArrowRight');
	const repos = market.getByRole('button', { name: 'Repositories' });
	await expect(repos).toBeFocused();
	await expect(repos).toHaveAttribute('aria-pressed', 'true');
	const add = market.getByRole('button', { name: 'Add repository' });
	const idle = await add.evaluate((el) => getComputedStyle(el).backgroundColor);
	await market.getByRole('textbox', { name: 'Repository catalog URL' }).fill('https://example.com/catalog.json');
	await expect(add).not.toHaveCSS('background-color', idle);
	await installed.click();
	const open = market.getByRole('button', { name: 'Open Logs', exact: true });
	await expect(open).toHaveCSS('height', '30px');
	await market.getByRole('button', { name: 'Manage Logs', exact: true }).click();
	await expect(market.locator('.manage-hero__actions button')).toHaveCSS('height', '38px');
	await market.getByRole('button', { name: 'Installed', exact: true }).click();
	await expect(open).toBeVisible();
});
