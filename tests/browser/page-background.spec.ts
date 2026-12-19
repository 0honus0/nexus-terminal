import { marketplaceFrontendBase } from '../../frontend/app/marketplace/marketplace-http-types.js';
import { expect, test } from './plugin-host-fixture.js';

test('市场、设置和插件窗口实时跟随壁纸和主题，单独覆盖只影响声明方', async ({ page, host: _host }) => {
	await page.setViewportSize({ width: 1600, height: 1000 });
	await page.emulateMedia({ reducedMotion: 'reduce', colorScheme: 'light' });
	await page.route('**' + marketplaceFrontendBase + '/*/*/index.js', (route) =>
		route.fulfill({
			contentType: 'text/javascript',
			body: `
			import { h } from 'vue';
			export function activate(ctx) {
				const component = () => h('div', 'Sample');
				ctx.contribute({
					applications: [
						{ id: 'auto', label: 'Default sample', component },
						{ id: 'plain', label: 'Plain sample', component, pageBackground: 'solid' },
						{ id: 'custom', label: 'Custom sample', component, scrollMode: 'window', pageBackground: { custom: '#123456' } }
					],
					themes: [{id:'test',label:'Test colors',mode:'dark',tokens:{
						'--ui-surface':'#253647','--ui-wallpaper-grid':'linear-gradient(#123456, #abcdef)'
					}}]
				});
				ctx.self.readiness.set({state:'ready'});
			}
		`,
		}),
	);
	await page.goto('/');
	const names = ['Plugin Marketplace', 'Default sample', 'Plain sample', 'Custom sample', 'Settings'];

	const frame = (name: string) =>
		page.getByRole('region', { name, exact: true }).and(page.locator('[data-window-id]'));

	for (const name of names) {
		// 启动图标可能被上一扇窗口挡住。
		await page.getByRole('button', { name, exact: true }).first().press('Enter');
		await expect(frame(name)).toBeVisible();
	}

	const body = (name: string) => frame(name).locator('.application-window__body');

	const backdrop = (name: string) =>
		body(name).evaluate((element) => getComputedStyle(element, '::before').backdropFilter);

	const image = () => body('Settings').evaluate((element) => getComputedStyle(element).backgroundImage);

	async function checkShared() {
		const expected = await image();
		expect(expected).not.toBe('none');
		for (const title of ['Plugin Marketplace', 'Default sample'])
			await expect(body(title)).toHaveCSS('background-image', expected);
		for (const name of names) {
			const override = name === 'Plain sample' || name === 'Custom sample';
			expect(await backdrop(name)).toBe(override ? 'none' : 'blur(12px)');
			await expect(body(name)).toHaveCSS('filter', 'none');
		}
		await expect(body('Custom sample')).toHaveCSS('background-color', 'rgb(18, 52, 86)');
		await expect(body('Plain sample')).toHaveCSS('background-image', 'none');
	}

	await checkShared();
	const sample = body('Custom sample').getByText('Sample', { exact: true });

	const size = () =>
		sample.evaluate((el) => {
			const parent = el.parentElement!;
			return { inset: parent.clientWidth - el.clientWidth, overflow: parent.scrollWidth - parent.clientWidth };
		});

	await sample.evaluate((el) => {
		el.style.cssText = 'container-type: inline-size; margin-inline: auto; padding: 24px';
	});
	await expect.poll(size).toEqual({ inset: 0, overflow: 0 });
	await sample.evaluate((el) => (el.style.marginInline = '16px'));
	await expect.poll(size).toEqual({ inset: 32, overflow: 0 });
	await sample.evaluate((el) => (el.style.inlineSize = '200px'));
	await expect(sample).toHaveCSS('width', '200px');
	for (const selector of ['.marketplace-app', '.settings-scroll'])
		await expect(page.locator(selector)).toHaveCSS('background-image', 'none');
	const initial = await image();
	await page.getByRole('combobox', { name: 'Wallpaper' }).click();
	await page.getByRole('option', { name: 'Dot Matrix' }).click();
	await expect.poll(image).not.toBe(initial);
	await checkShared();
	const grid = await image();
	await page.getByRole('button', { name: 'Dark', exact: true }).click();
	await expect.poll(image).not.toBe(grid);
	await checkShared();
	await page.getByRole('combobox', { name: 'Theme source' }).click();
	await page.getByRole('option', { name: 'Test colors' }).click();
	await expect.poll(image).toContain('rgb(171, 205, 239)');
	await expect(body('Plain sample')).toHaveCSS('background-color', 'rgb(37, 54, 71)');
	await checkShared();
});
