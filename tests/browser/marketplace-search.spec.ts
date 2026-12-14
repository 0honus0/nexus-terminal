import { expect, test } from './plugin-host-fixture.js';
import manifest from '../fixtures/plugins/test/package.json' with { type: 'json' };

test('已安装搜索临时展开命中组，换词重置临时折叠，清空恢复原分组状态', async ({ page, host: _host }) => {
	await page.route('**/api/plugins/*/manager/plugins', (route) =>
		route.fulfill({
			json: {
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
		await market.getByRole('button', { name: 'Manage installed plugins' }).click();
		const app = market.locator('[data-kind="application"].marketplace-installed-group');
		const toggle = app.getByRole('heading').getByRole('button');
		const card = app.getByRole('button', { name: 'Manage Counter', exact: true });
		const builtin = market.getByRole('button', { name: 'Built in', exact: true });
		await expect(card).toBeVisible();
		await toggle.click();
		await builtin.click();
		await expect(card).toBeHidden();
		await market.getByRole('button', { name: 'Search', exact: true }).click();
		const search = market.getByRole('searchbox');
		await search.fill('Counter');
		await expect(card).toBeVisible();
		await toggle.click();
		await expect(card).toBeHidden();
		await search.fill(manifest.name);
		await expect(card).toBeVisible();
		await search.fill('Logs');
		await expect(market.getByRole('button', { name: 'Manage Logs', exact: true })).toBeVisible();
		await search.clear();
		await expect(toggle).toHaveAttribute('aria-expanded', 'false');
		await expect(builtin).toHaveAttribute('aria-expanded', 'false');
	}
});

test('发现卡片与详情的默认正式版本一致，同版本保留宿主的来源顺序', async ({ page, host: _host }) => {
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
			peerDependencies: { 'nexus-terminal': '>=0.0.2' },
			nexus: { kind: 'application', entry: { frontend: 'index.js' } },
		},
	}));
	await page.route('**/api/plugins/*/plugins', (route) => route.fulfill({ json: { items: [{ id, versions }] } }));
	await page.goto('/');
	await page.getByRole('button', { name: 'Plugin Marketplace', exact: true }).click();
	const market = page.getByRole('region', { name: 'Plugin Marketplace' });
	await expect(market.locator('.catalog-card__name')).toHaveText('Current');
	await market.getByRole('button', { name: 'Search', exact: true }).click();
	await market.getByRole('searchbox').fill('Current');
	await market.locator('.catalog-card').click();
	const choices = page.getByRole('dialog').getByRole('combobox');
	await expect(choices.last()).toHaveText('1.0.0 · ' + primary);
	await choices.last().click();
	await expect(page.getByRole('option', { name: '1.0.0 · ' + other })).toBeVisible();
});

test('市场卡片跟随主题圆角，切回内置主题恢复默认值', async ({ page, host: _host }) => {
	await page.goto('/');
	await page.getByRole('button', { name: 'Plugin Marketplace', exact: true }).click();
	const market = page.getByRole('region', { name: 'Plugin Marketplace' });
	await market.getByRole('button', { name: 'Manage installed plugins' }).click();
	const card = market.locator('.installed-card').first();
	await expect(card).toHaveCSS('border-top-left-radius', '12px');
	for (const radius of ['0px', '32px', '']) {
		await page.evaluate((value) => document.documentElement.style.setProperty('--ui-card-radius', value), radius);
		await expect(card).toHaveCSS('border-top-left-radius', radius || '12px');
		await expect(market.locator('.marketplace-toolbar [data-ui-part="toolbar-content"]')).toHaveCSS(
			'border-top-left-radius',
			'12px',
		);
	}
});

test('操作通知仍显示时可直接切换市场页面和搜索', async ({ page, host: _host }) => {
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
	await market.getByRole('button', { name: 'Manage installed plugins' }).click();
	await market.getByRole('textbox', { name: 'Repository catalog URL' }).fill(repository.url);
	await market.getByRole('button', { name: 'Add repository' }).click();
	const notice = page.locator('[data-ui="toast"]').filter({ hasText: 'Repository updated.' });
	await expect(notice).toBeVisible();

	const discover = market.getByRole('button', { name: 'Discover', exact: true });
	await discover.click();
	await expect(discover).toHaveAttribute('aria-pressed', 'true');
	await page.setViewportSize({ width: 390, height: 844 });
	await market.getByRole('button', { name: 'Search', exact: true }).click();
	await expect(market.getByRole('searchbox')).toBeFocused();
	expect(await notice.isVisible()).toBe(true);
});
