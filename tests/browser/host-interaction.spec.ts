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
	await expect.poll(positions).toEqual([
		[0, 0],
		[0, 0],
	]);
	await page.setViewportSize({ width: 1440, height: 900 });
	await expect.poll(positions).toEqual(original);
});

test('桌面工具栏展开前的悬停帧只绘制把手', async ({ page, host: _host }) => {
	await page.goto('/');
	const reveal = page.locator('.dock-reveal');
	await expect(reveal).toBeVisible();
	// Sample before Vue hides the trigger and the pointer moves onto the toolbar.
	await reveal.evaluate((button) => {
		button.parentElement!.querySelector('.desktop-dock')!.addEventListener('pointerover', (event) => {
			if (event.target instanceof Element && event.target.closest('button')) button.dataset.passedButton = 'true';
		});
		button.addEventListener(
			'pointerover',
			() => {
				button.dataset.hoverFill = getComputedStyle(button).backgroundColor;
			},
			{ once: true },
		);
	});
	const bounds = (await reveal.boundingBox())!;
	await page.mouse.move(bounds.x + bounds.width / 2, bounds.y + bounds.height / 2);
	await expect(reveal).toHaveAttribute('data-hover-fill', 'rgba(0, 0, 0, 0)');
	await expect(reveal).toHaveAttribute('aria-expanded', 'true');
	const dock = page.locator('.desktop-dock');
	await expect(dock).toBeVisible();
	await dock.evaluate((el) => Promise.all(el.getAnimations().map((animation) => animation.finished)).then(() => {}));
	await expect(reveal).not.toHaveAttribute('data-passed-button', 'true');
	await dock.getByRole('button', { name: 'Edit desktop' }).hover();
	await expect(reveal).toHaveAttribute('data-passed-button', 'true');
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

for (const width of [320, 390]) {
	test('顶部提示不遮挡手机窗口关闭按钮 ' + width, async ({ page, host: _host }) => {
		await page.emulateMedia({ reducedMotion: 'reduce' });
		await page.setViewportSize({ width, height: 844 });
		await page.goto('/?plugin-notices');
		await page.getByRole('button', { name: 'Counter', exact: true }).click();
		const app = page.getByRole('region', { name: 'Counter', exact: true });
		const close = app.getByRole('button', { name: 'Close application', exact: true });
		await app.getByRole('button', { name: 'Increment' }).click();
		const toast = page.locator('[data-ui="toast"]').filter({ hasText: 'Saved 1 item(s).' });
		await expect(toast).toBeVisible();
		expect(
			await close.evaluate((el) => {
				const { x, y, width, height } = el.getBoundingClientRect();
				return el.contains(document.elementFromPoint(x + width / 2, y + height / 2));
			}),
		).toBe(true);
		await close.click();
		await expect(app).toBeHidden();
	});
}
