import { expect, test } from './plugin-host-fixture.js';

test('同尺寸窗口切换桌面分档后仍错开，回到宽屏时恢复默认位置', async ({ page, host: _host }) => {
	await page.emulateMedia({ reducedMotion: 'reduce' });
	await page.setViewportSize({ width: 1440, height: 900 });
	await page.goto('/');
	await page.getByRole('button', { name: 'Logs', exact: true }).click();
	await page.getByRole('button', { name: 'Plugin Marketplace', exact: true }).click();
	const windows = page.locator('[data-window-id]');
	await expect(windows).toHaveCount(2);
	const positions = () =>
		windows.evaluateAll((items) =>
			items.map((item) => {
				const { x, y } = item.getBoundingClientRect();
				return [x, y];
			}),
		);
	const original = await positions();
	expect(original[0]).not.toEqual(original[1]);
	await page.setViewportSize({ width: 1199, height: 900 });
	await expect.poll(positions).not.toEqual(original);
	const middle = await positions();
	expect(middle[0]).not.toEqual(middle[1]);
	await page.setViewportSize({ width: 639, height: 900 });
	await expect.poll(positions).toEqual([[0, 0], [0, 0]]);
	await page.setViewportSize({ width: 1440, height: 900 });
	await expect.poll(positions).toEqual(original);
});

test('键盘进入桌面工具栏后焦点转移到可见操作，退出后回到入口', async ({ page, host: _host }) => {
	await page.emulateMedia({ reducedMotion: 'reduce' });
	await page.goto('/');
	const reveal = page.locator('.dock-reveal');
	await expect(reveal).toBeVisible();
	await reveal.focus();
	const edit = page.getByRole('button', { name: 'Edit desktop', exact: true });
	await expect(edit).toBeVisible();
	await expect(edit).toBeFocused();
	if (await page.getByRole('tooltip').count()) await page.keyboard.press('Escape');
	await page.keyboard.press('Escape');
	await expect(reveal).toBeFocused();
	await expect(reveal).toHaveAttribute('aria-expanded', 'false');
});
