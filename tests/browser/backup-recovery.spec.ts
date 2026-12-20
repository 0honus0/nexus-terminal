import { randomUUID } from 'node:crypto';
import { backupBase } from '../../frontend/app/backup/backup-http-types.js';
import { expect, test } from './plugin-host-fixture.js';

for (const width of [320, 1440]) {
	test.describe(`Backup recovery at ${width}px`, () => {
		test.use({
			viewport: { width, height: width === 320 ? 568 : 900 },
			hasTouch: width === 320,
			isMobile: width === 320,
			reducedMotion: 'reduce',
		});
		test('shows recovery requirements, discards expired plans and reconciles a lost receipt', async ({
			page,
			host,
		}) => {
			host.setPluginVersion(null);
			const jobId = randomUUID();
			let previews = 0,
				restores = 0;
			const problem = { status: 409, type: 'about:blank' };
			await page.route('**' + backupBase + '/status', (r) =>
				r.fulfill({ json: { job: restores === 2 ? { id: jobId, state: 'succeeded' } : null } }),
			);
			await page.route('**' + backupBase + '/preview', (r) => {
				if (++previews === 1)
					return r.fulfill({
						status: 409,
						json: {
							...problem,
							code: 'BACKUP_PLUGIN_DEPENDENCY_UNAVAILABLE',
							details: [
								{ pluginId: '@nexus-terminal/workspace', required: '0.0.3' },
								{ pluginId: '@nexus-terminal/file-manager', required: '0.0.3', installed: '0.0.2' },
							],
						},
					});
				return r.fulfill({
					json: { token: randomUUID(), jobId: previews === 3 ? jobId : randomUUID(), tables: [] },
				});
			});
			await page.route('**' + backupBase + '/restore', (r) =>
				++restores === 1
					? r.fulfill({ status: 409, json: { ...problem, code: 'BACKUP_PREVIEW_EXPIRED' } })
					: r.abort('connectionclosed'),
			);
			await page.goto('/');
			await page.getByRole('button', { name: 'Backup and Restore', exact: true }).click();
			const backup = page.locator('.nexus-backup');
			const opener = backup.getByRole('button', { name: 'Preview restore', exact: true });
			const dialog = page.getByRole('dialog', { name: 'Preview restore', exact: true });
			const confirm = dialog.getByRole('button', { name: 'Overwrite and restore', exact: true });
			await backup.locator('input[type=file]').setInputFiles({
				name: 'example.json',
				mimeType: 'application/json',
				buffer: Buffer.from('{"format":1,"payload":"AA=="}'),
			});
			await backup.locator('input[autocomplete=off]').fill('fixture');
			await opener.click();
			const requirements = backup.getByRole('alert');
			await expect(requirements).toContainText('@nexus-terminal/workspace');
			await expect(requirements).toContainText('0.0.3');
			await expect(requirements).toContainText('@nexus-terminal/file-manager');
			await expect(requirements).toContainText('0.0.2');
			expect(await requirements.evaluate((el) => el.scrollWidth - el.clientWidth)).toBe(0);
			await expect(dialog).toHaveCount(0);
			await opener.click();
			await expect(requirements).toHaveCount(0);
			await expect(dialog).toContainText('Restored sign-in bindings can change who has access.');
			await confirm.click();
			await expect(dialog).toHaveCount(0);
			await expect(opener).toBeFocused();
			expect(restores).toBe(1);
			await opener.click();
			await confirm.click();
			await expect(dialog).toHaveCount(0);
			await expect(page.getByText('Restore complete.', { exact: true })).toBeVisible();
			await expect(page.getByText('The backup request failed.', { exact: true })).toHaveCount(0);
			expect(restores).toBe(2);
		});
	});
}
