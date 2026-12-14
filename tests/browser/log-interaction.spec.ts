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
					window.addEventListener('log-review-events', ({ detail }) => {
						for (let i = 0; i < detail; i++)
							context.app.log.report({
								level: i % 2 ? 'warn' : 'info',
								code: 'TEST_NEWEST_ORDER',
								params: { message: i % 3 ? 'batch-a' : 'batch-b', index: i },
							});
					});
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

for (const [width, height, touch] of [
	[1440, 900, false],
	[390, 844, true],
	[320, 240, true],
] as const) {
	test.describe('筛选后的日志位置 ' + width + '×' + height, () => {
		test.use({ viewport: { width, height }, isMobile: touch, hasTouch: touch });

		test('筛选后从最新开始，同一查询与实时日志保持阅读位置', async ({ page }) => {
			await page.goto('/');
			await page.getByRole('button', { name: 'Logs', exact: true }).click();
			const search = page.getByRole('searchbox');
			const severity = page.getByRole('combobox', { name: 'Log level' });
			const viewport = page.locator('.log-results [data-ui-scroll-viewport]');
			const rows = page.locator('.log-row summary');

			const position = () => viewport.evaluate((node) => node.scrollTop);

			const report = (detail: number) =>
				page.evaluate(
					(count) => dispatchEvent(new CustomEvent('log-review-events', { detail: count })),
					detail,
				);

			await expect(rows).toHaveCount(12);
			await report(92);
			await expect(rows).toHaveCount(104);

			const goToEnd = async () => {
				await rows.last().scrollIntoViewIfNeeded();
				await expect.poll(position).toBeGreaterThan(100);
			};

			const expectLatest = async (count: number) => {
				await expect(rows).toHaveCount(count);
				await expect.poll(position).toBe(0);
				await expect(rows.first()).toBeInViewport();
			};

			await goToEnd();
			await search.fill('batch-a');
			await expectLatest(61);
			await goToEnd();
			await search.fill(' BATCH-A ');
			await expect(rows).toHaveCount(61);
			await expect.poll(position).toBeGreaterThan(100);

			const pinned = rows.last();
			await expect(pinned).toBeInViewport();
			await report(5);
			await expect(rows).toHaveCount(64);
			await expect(pinned).toBeInViewport();
			await expect.poll(position).toBeGreaterThan(100);

			if (touch) await severity.tap();
			else {
				await severity.focus();
				await severity.press('Enter');
			}
			await page.getByRole('option', { name: 'Warning', exact: true }).click();
			await expectLatest(32);
			await goToEnd();
			await search.fill('no such test log');
			await expect(page.getByText('No matching logs', { exact: true })).toBeVisible();
			await search.clear();
			await expectLatest(48);
		});
	});
}

for (const [width, height, touch] of [
	[1440, 900, false],
	[390, 844, true],
] as const) {
	test.describe('最小化期间的阅读位置 ' + width, () => {
		test.use({ viewport: { width, height }, isMobile: touch, hasTouch: touch });

		test('隐藏时追加日志仍停在原记录，原记录全部淘汰后回到最新', async ({ page }) => {
			await page.goto('/');
			const launcher = page.getByRole('button', { name: 'Logs', exact: true });
			const minimize = page.getByRole('button', { name: 'Minimize', exact: true });
			const viewport = page.locator('.log-results [data-ui-scroll-viewport]');
			const rows = page.locator('.log-row');
			const opened = rows.locator('details[open] summary');

			const report = (detail: number) =>
				page.evaluate(
					(count) => dispatchEvent(new CustomEvent('log-review-events', { detail: count })),
					detail,
				);

			await launcher.click();
			await expect(rows).toHaveCount(12);
			await report(64);
			await page.getByRole('searchbox').fill('TEST_NEWEST_ORDER');
			await expect(rows).toHaveCount(64);
			await rows.nth(30).locator('summary').click();
			await expect(opened).toBeInViewport();
			const before = (await opened.boundingBox())!.y;
			await minimize.click();
			await expect(viewport).toBeHidden();
			await report(15);
			await launcher.click();
			await expect(rows).toHaveCount(79);
			await expect(opened).toBeInViewport();
			// An odd number of fractional-height rows may land between two scroll pixels.
			await expect.poll(async () => Math.abs((await opened.boundingBox())!.y - before)).toBeLessThanOrEqual(1);

			await minimize.click();
			await expect(viewport).toBeHidden();
			await report(500);
			await launcher.click();
			await expect(rows).toHaveCount(500);
			await expect(opened).toHaveCount(0);
			await expect(rows.first()).toBeInViewport();

			await minimize.click();
			await expect(viewport).toBeHidden();
			await report(12);
			await launcher.click();
			await expect(rows.first()).toBeInViewport();
			await expect.poll(() => viewport.evaluate((node) => node.scrollTop)).toBe(0);
		});
	});
}
