import type { Page } from '@playwright/test';
import { expect, test } from './plugin-host-fixture.js';

// Chromium fixture: software-keyboard geometry only. No real keyboard, login or password data.
async function setVisualViewport(page: Page, height: number, offsetTop: number): Promise<void> {
	await page.evaluate(
		async (values) => {
			const viewport = window.visualViewport!;
			for (const [key, value] of Object.entries(values))
				Object.defineProperty(viewport, key, { configurable: true, value });
			viewport.dispatchEvent(new Event('resize'));
			viewport.dispatchEvent(new Event('scroll'));
			await new Promise<void>((resolve) => requestAnimationFrame(() => requestAnimationFrame(() => resolve())));
		},
		{ height, offsetTop, scale: 1 },
	);
}

for (const [width, height, visible] of [
	[390, 844, 480],
	[320, 568, 320],
] as const) {
	test('模拟软键盘后弹窗与页脚仍可操作 ' + width, async ({ page, host: _host }) => {
		await page.emulateMedia({ reducedMotion: 'reduce' });
		await page.setViewportSize({ width, height });
		await page.goto('/');
		await page.getByRole('button', { name: 'Settings', exact: true }).click();
		await page.getByRole('button', { name: 'Account', exact: true }).click();
		await page.getByRole('button', { name: 'Change password', exact: true }).click();
		const dialog = page.getByRole('dialog', { name: 'Change password', exact: true });
		const field = dialog.getByLabel('Confirm new password', { exact: true });
		await field.focus();
		await expect(field).toBeFocused();
		const errors: string[] = [];
		for (const [h, y] of [
			[height, 0],
			[visible, 0],
			[visible, 90],
			[height, 0],
		] as const) {
			await setVisualViewport(page, h, y);
			const metrics = await dialog.evaluate((element) => {
				const rect = (el: Element) => {
					const { top, bottom } = el.getBoundingClientRect();
					return [top, bottom] as const;
				};

				return {
					dialog: rect(element),
					footer: rect(element.querySelector('[data-ui-part="dialog-footer"]')!),
					field: rect(element.querySelector('input[name="confirm-new-password"]')!),
					body: rect(element.querySelector('[data-ui-part="dialog-body"] [data-ui-scroll-viewport]')!),
					layer: rect(document.querySelector('.window-layer')!),
				};
			});
			for (const part of ['layer', 'dialog', 'footer', 'field'] as const) {
				const [top, bottom] = metrics[part];
				if (top < y - 1 || bottom > y + h + 1)
					errors.push(part + ': ' + [top, bottom] + ' outside ' + [y, y + h]);
			}
			if (metrics.field[0] < metrics.body[0] - 1 || metrics.field[1] > metrics.body[1] + 1)
				errors.push('field clipped within body at ' + [h, y]);
			await expect(field).toBeFocused();
			const clearance = await field.evaluate((input) => {
				const viewport = input.closest('[data-ui-scroll-viewport]')!;
				const frame = viewport.getBoundingClientRect();
				const bounds = input.getBoundingClientRect();
				return {
					inline: Math.min(bounds.left - frame.left, frame.right - bounds.right),
					overflow: viewport.scrollWidth - viewport.clientWidth,
				};
			});
			expect(clearance.inline).toBeGreaterThanOrEqual(4);
			expect(clearance.overflow).toBe(0);
		}
		await dialog.getByRole('button', { name: 'Cancel', exact: true }).click();
		await expect(dialog).toHaveCount(0);
		expect(errors).toEqual([]);
	});
}

test('模拟可视区域下移时顶部 Toast 仍在屏内', async ({ page, host: _host }) => {
	await page.emulateMedia({ reducedMotion: 'reduce' });
	await page.setViewportSize({ width: 390, height: 844 });
	await page.goto('/?plugin-notices');
	await page.getByRole('button', { name: 'Counter', exact: true }).click();
	await page.getByRole('region', { name: 'Counter', exact: true }).getByRole('button', { name: 'Increment' }).click();
	const toast = page.locator('[data-ui="toast"]').filter({ hasText: 'Saved 1 item(s).' });
	await expect(toast).toBeVisible();
	const errors: string[] = [];
	for (const offset of [0, 90, 0]) {
		await setVisualViewport(page, 480, offset);
		const bounds = await toast.boundingBox();
		if (!bounds || bounds.y < offset || bounds.y + bounds.height > offset + 480)
			errors.push('toast outside visible viewport at ' + offset);
	}
	await page.keyboard.press('Escape');
	await expect(toast).toHaveCount(0);
	expect(errors).toEqual([]);
});
