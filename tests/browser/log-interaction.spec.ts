import { expect, test } from './plugin-host-fixture.js';
import { marketplaceFrontendBase } from '../../frontend/app/marketplace/marketplace-http-types.js';

test.beforeEach(async ({ page, host: _host }) => {
	await page.emulateMedia({ reducedMotion: 'reduce' });
	await page.route('**' + marketplaceFrontendBase + '/*/*/index.js', (route) =>
		route.fulfill({
			contentType: 'application/javascript',
			body: `
				export function activate(context) {
					for (let i = 0; i < 12; i++)
						context.app.log.report({ level: 'info', code: 'TEST_LOG_SAMPLE', params: { index: i } });
					context.self.readiness.set({ state: 'ready' });
				}
			`,
		}),
	);
});

for (const [width, height] of [
	[1440, 900],
	[320, 568],
	[320, 240],
] as const) {
	test('滚到日志末尾时搜索栏保持原位 ' + width + '×' + height, async ({ page }) => {
		await page.setViewportSize({ width, height });
		await page.goto('/');
		await page.getByRole('button', { name: 'Logs', exact: true }).click();
		const search = page.getByRole('searchbox');
		await search.fill('TEST_LOG_SAMPLE');
		const summaries = page.locator('.log-row summary');
		await expect(summaries).toHaveCount(12);
		const before = await search.boundingBox();
		await summaries.last().scrollIntoViewIfNeeded();
		await expect(summaries.last()).toBeInViewport();
		expect((await search.boundingBox())!.y).toBeCloseTo(before!.y, 0);
	});
}

test.describe('手机日志详情', () => {
	test.use({ hasTouch: true, isMobile: true, viewport: { width: 320, height: 568 } });

	test('浏览器返回先收起详情，保留搜索，再最小化应用', async ({ page }) => {
		await page.goto('/');
		await page.getByRole('button', { name: 'Logs', exact: true }).tap();
		const search = page.getByRole('searchbox');
		await search.fill('TEST_LOG_SAMPLE');
		const row = page.locator('.log-row').first();
		await row.locator('summary').tap();
		await expect(row.locator('details[open]')).toBeVisible();
		await page.goBack();
		await expect(row.locator('details[open]')).toHaveCount(0);
		await expect(search).toBeVisible();
		await expect(search).toHaveValue('TEST_LOG_SAMPLE');
		await page.goBack();
		await expect(search).toBeHidden();
	});
});
