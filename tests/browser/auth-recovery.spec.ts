import { expect, test } from './plugin-host-fixture.js';

for (const manual of [true, false]) {
	test(`Startup recovers from repeated session failures ${manual ? 'by request' : 'automatically'}`, async ({
		page,
	}) => {
		await page.setViewportSize({ width: 320, height: 568 });
		let reads = 0,
			navigations = 0;
		const hold = Promise.withResolvers<void>();
		page.on('framenavigated', (frame) => {
			if (frame === page.mainFrame()) navigations++;
		});
		await page.route('**/api/auth/state', async (route) => {
			if (++reads <= 3)
				return route.fulfill({
					status: 503,
					json: { type: 'about:blank', status: 503, code: 'AUTH_REQUEST_FAILED' },
				});
			await hold.promise;
			await route.fulfill({ json: { account: null, initialized: true, methods: [] } });
		});
		await page.route('**/api/marketplace/frontends/prelogin', (route) => route.fulfill({ json: { items: [] } }));
		await page.goto('/login');
		const retry = page.getByRole('button', { name: 'Try again', exact: true });
		const warning = page.getByRole('alert').filter({ hasText: 'Could not check the sign-in status.' });
		try {
			await expect.poll(() => reads).toBeGreaterThan(0);
			await expect(retry).toHaveCount(0);
			await expect(warning).toBeVisible({ timeout: 11000 });
			await expect(retry).toBeEnabled();
			expect(reads).toBe(3);
			if (manual) await retry.click();
			await expect(retry).toBeDisabled({ timeout: 5000 });
			await expect.poll(() => reads).toBe(4);
			if (manual) {
				// A resume notification during the manual read must reuse its in-flight request.
				await page.evaluate(() => {
					window.dispatchEvent(new PageTransitionEvent('pagehide', { persisted: true }));
					window.dispatchEvent(new PageTransitionEvent('pageshow', { persisted: true }));
				});
			}
		} finally {
			hold.resolve();
		}
		await expect(page.getByRole('button', { name: 'Sign in', exact: true })).toBeVisible();
		await expect(warning).toHaveCount(0);
		expect(reads).toBe(4);
		expect(navigations).toBe(1);
		expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBe(0);
	});
}
