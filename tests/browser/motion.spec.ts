import { marketplaceFrontendBase } from '../../frontend/app/marketplace/marketplace-http-types.js';
import { expect, test } from './plugin-host-fixture.js';

test('窗口、市场、插件 SDK 和加载按钮共享动态效果开关与预览速度', async ({ page, host: _host }) => {
	await page.emulateMedia({ reducedMotion: 'no-preference' });
	await page.route('**' + marketplaceFrontendBase + '/*/*/index.js', (route) =>
		route.fulfill({
			contentType: 'text/javascript',
			body: `
				import { h } from 'vue';
				import { UiButton, useUiMotionSettings } from 'nexus-terminal/browser/ui';
				export function activate(ctx) {
					const component = {
						setup() {
							const { enabled, speed } = useUiMotionSettings();
							return () => h('div', [
								h('output', String(enabled.value) + '/' + speed.value),
								h(UiButton, { loading: true }, () => 'Busy'),
								h(UiButton, { loading: true, iconOnly: true, 'aria-label': 'Sync' }, () => 'Sync')
							]);
						}
					};
					ctx.contribute({ applications: [{ id: 'demo', label: 'Motion demo', component }] });
					ctx.self.readiness.set({ state: 'ready' });
				}`,
		}),
	);
	await page.goto('/');

	const launch = (name: string) => page.getByRole('button', { name, exact: true }).first().press('Enter');

	await launch('Motion demo');
	const plugin = page.getByRole('region', { name: 'Motion demo', exact: true }).first();
	const busy = plugin.getByRole('button', { name: 'Busy' });
	const spinner = busy.locator('.ui-button__spinner');
	const icon = plugin.getByRole('button', { name: 'Sync' }).locator('[data-ui-part="button-content"]');
	await expect(spinner).toBeVisible();
	await launch('Plugin Marketplace');
	await page.getByRole('button', { name: 'Manage installed plugins' }).click();
	const manage = page.getByRole('button', { name: 'Manage Logs', exact: true });
	await expect(manage).toBeVisible();
	await launch('Settings');
	await page.getByRole('button', { name: 'Windows & controls', exact: true }).click();
	const speed = page.getByRole('slider', { name: 'Animation speed' });
	const motion = page.getByRole('switch', { name: 'Motion effects' });

	async function check(enabled: boolean, rate: number) {
		await expect(plugin.locator('output')).toHaveText(String(enabled) + '/' + rate);
		await expect(busy).toHaveAttribute('aria-busy', 'true');
		for (const indicator of [spinner, icon]) {
			if (enabled) await expect(indicator).toHaveCSS('animation-duration', 0.82 / rate + 's');
			else await expect(indicator).toHaveCSS('animation-name', 'none');
		}
		await expect
			.poll(() =>
				manage.evaluate((node) =>
					parseFloat(getComputedStyle(node.closest('.installed-card')!, '::after').transitionDuration),
				),
			)
			.toBeCloseTo(enabled ? 0.14 / rate : 0);
	}

	await speed.press('Home');
	await check(true, 0.5);
	await speed.press('End');
	await check(true, 2);
	await motion.click();
	await check(false, 2);
	await expect(speed).toHaveAttribute('data-disabled', '');
	await motion.click();
	await check(true, 2);
	await page.emulateMedia({ reducedMotion: 'reduce' });
	await check(false, 2);
	await expect(motion).toBeChecked();
	await page.emulateMedia({ reducedMotion: 'no-preference' });
	await check(true, 2);
});
