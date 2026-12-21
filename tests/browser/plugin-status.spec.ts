import { installedPluginsPath } from '../fixtures/builtin-api.js';
import { pluginFrontendBase } from '../../frontend/plugin/registry/registry-http-types.js';
import manifest from '../fixtures/plugins/test/package.json' with { type: 'json' };
import { expect, test } from './plugin-host-fixture.js';

const installed = {
	pluginId: manifest.name,
	version: manifest.version,
	kind: 'extension',
	enabled: true,
	source: { kind: 'local' },
	dependsOn: {},
	hasBackend: false,
	runtime: null,
	issue: null,
};

for (const failure of [true, false]) {
	test(`无应用入口的浏览器插件按实例显示${failure ? '激活失败' : '待配置'}`, async ({ page, host: _host }) => {
		await page.route('**' + installedPluginsPath, (route) =>
			route.fulfill({
				json: { revision: 'initial', items: [installed] },
			}),
		);
		await page.route('**' + pluginFrontendBase + '/*/*/index.js', (route) =>
			route.fulfill({
				contentType: 'text/javascript',
				body: failure
					? "export function activate(){ throw new Error('activation failed') }"
					: "export function activate(ctx){ ctx.self.readiness.set({state:'pending',reason:{code:'PLUGIN_CONFIGURATION_REQUIRED'}}) }",
			}),
		);
		await page.goto('/');
		await page.getByRole('button', { name: 'Plugin Marketplace', exact: true }).click();
		await page.getByRole('button', { name: 'Manage installed plugins', exact: true }).click();
		const card = page.locator(`[data-marketplace-plugin="${manifest.name}"] [data-status]`);
		await expect(card).toHaveAttribute('data-status', failure ? 'failed' : 'configuration');
		const expected = failure ? 'Error' : 'Needs setup';
		await expect(card).toContainText(expected);
		await card.getByRole('button', { name: 'Manage Test', exact: true }).filter({ hasText: 'Manage' }).click();
		const details = page.getByRole('region', { name: 'Test', exact: true });
		await expect(details.getByText(expected, { exact: true })).toBeVisible();
	});
}

test('升级期间保留桌面预览，激活完成后删除新版缺少的入口', async ({ page, host }) => {
	let version = manifest.version;
	const released = Promise.withResolvers<void>();
	await page.route('**' + installedPluginsPath, (route) =>
		route.fulfill({
			json: { revision: host.inventoryRevision(), items: [{ ...installed, version, kind: 'application' }] },
		}),
	);
	await page.route('**' + pluginFrontendBase + '/*/*/index.js', async (route) => {
		const upgrade = version !== manifest.version;
		if (upgrade) await released.promise;
		await route.fulfill({
			contentType: 'text/javascript',
			body: `
			export function activate(ctx) {
				const ids = ${JSON.stringify(upgrade ? ['Kept'] : ['Kept', 'Removed'])};
				ctx.contribute({applications:ids.map(id=>({id,label:id,component:()=>null}))});
				ctx.self.readiness.set({state:'ready'});
			}
		`,
		});
	});

	const hasOldKey = () => JSON.stringify(host.layout()).includes(manifest.name + ':applications:Removed');

	await page.goto('/');
	await expect(page.getByRole('button', { name: 'Removed', exact: true })).toBeVisible();
	await expect.poll(hasOldKey).toBe(true);
	version = '2.0.0';
	await page.goto('about:blank');
	host.changeInventory();
	host.setPluginVersion(version);
	const requested = page.waitForRequest('**' + pluginFrontendBase + '/*/2.0.0/index.js');
	try {
		await page.goto('/');
		await requested;
		await expect(page.locator('.desktop-shell')).toBeVisible();
		expect(await hasOldKey()).toBe(true);
	} finally {
		released.resolve();
	}
	await expect(page.getByRole('button', { name: 'Kept', exact: true })).toBeVisible();
	await expect.poll(hasOldKey).toBe(false);
	await expect(page.getByRole('button', { name: 'Removed', exact: true })).toHaveCount(0);
});

test('插件通过浏览器 SDK 读取的状态与市场同步更新', async ({ page, host: _host }) => {
	await page.route('**' + installedPluginsPath, (route) =>
		route.fulfill({ json: { revision: 'initial', items: [installed] } }),
	);
	await page.route('**' + pluginFrontendBase + '/*/*/index.js', (route) =>
		route.fulfill({
			contentType: 'text/javascript',
			body: `
   import { PluginStatus } from 'nexus-terminal/browser';
   import { watchEffect } from 'vue';
   export function activate(ctx) {
    ctx.self.readiness.set({state:'pending',reason:{code:'PLUGIN_CONFIGURATION_REQUIRED'}});
    const complete = () => ctx.self.readiness.set({state:'ready'});
    document.addEventListener('complete-setup',complete,{signal:ctx.signal});
    watchEffect(() => {
     const current=ctx.self.status;
     document.documentElement.dataset.pluginStatus=Object.keys(PluginStatus).find(key=>PluginStatus[key]===current);
    });
   }
  `,
		}),
	);
	await page.goto('/');
	await page.getByRole('button', { name: 'Plugin Marketplace', exact: true }).click();
	await page.getByRole('button', { name: 'Manage installed plugins', exact: true }).click();
	const card = page.locator(`[data-marketplace-plugin="${manifest.name}"] [data-status]`);
	await expect(card).toHaveAttribute('data-status', 'configuration');
	await expect(page.locator('html')).toHaveAttribute('data-plugin-status', 'Configuration');
	await page.evaluate(() => document.dispatchEvent(new Event('complete-setup')));
	await expect(card).toHaveAttribute('data-status', 'available');
	await expect(page.locator('html')).toHaveAttribute('data-plugin-status', 'Available');
});
