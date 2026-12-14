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
