import { afterEach, expect, it, vi } from 'vitest';
import { flushPromises, mount } from '@vue/test-utils';
import { createI18n } from 'vue-i18n';
import { authMessages } from '../../../src/auth/browser/auth-api.js';
import { appMessages } from '../../../src/app/browser/app-messages.js';
import BackupApp from '../../../src/backup/browser/BackupApp.vue';
import type { BackupApi } from '../../../src/backup/browser/backup-api.js';
import type { StateClient } from '../../../src/state/browser/state-api.js';
import type { BackupStatusSchema } from '../../../src/backup/backup-http-types.js';
import type { z } from 'zod';

type Job = z.infer<typeof BackupStatusSchema>;
const job: Job = { id: '00000000-0000-4000-8000-000000000001', state: 'restoring' };

function render(
	initial: Job | null | Promise<Job | null> = null,
	live = true,
	operations?: Pick<BackupApi, 'preview' | 'restore'>,
) {
	let update!: (job: Job | null) => void;
	const status = vi.fn(async () => ({ job: await initial }));
	const report = vi.fn();
	const api = { status, ...operations } as unknown as BackupApi;
	const state = {
		subscribe(_topic: unknown, _schema: unknown, observer: { updated: (value: { job: Job | null }) => void }) {
			update = (value) => observer.updated({ job: value });
			return () => {};
		},
	} as unknown as Pick<StateClient, 'subscribe'>;
	const wrapper = mount(BackupApp, {
		attachTo: document.body,
		props: { api, state: live ? state : undefined, log: { report } },
		global: {
			plugins: [
				createI18n({
					legacy: false,
					locale: 'en',
					messages: {
						en: { ...appMessages.en, ...authMessages.en },
						zh: { ...appMessages.zh, ...authMessages.zh },
					},
				}),
			],
		},
	});
	return { wrapper, update, report, status };
}

afterEach(() => {
	vi.useRealTimers();
	document.body.innerHTML = '';
});

it.each(['succeeded', 'failed'] as const)('shows restore progress and reports %s once', async (result) => {
	const { wrapper, update, report } = render();
	try {
		await flushPromises();
		update(job);
		await flushPromises();
		expect(wrapper.get('.backup-action[aria-busy="true"]').text()).toBe('Restore');
		const finished = { ...job, state: result };
		update(finished);
		update(finished);
		update(job);
		await flushPromises();
		expect(wrapper.find('.backup-action[aria-busy="true"]').exists()).toBe(false);
		expect(report).toHaveBeenCalledExactlyOnceWith(
			expect.objectContaining({
				code: result === 'succeeded' ? 'BACKUP_RESTORED' : 'BACKUP_RESTORE_FAILED',
				userVisible: true,
			}),
		);
	} finally {
		wrapper.unmount();
	}
});

it('does not replay a historical restore notification on reopening the page', async () => {
	const { wrapper, report } = render({ ...job, state: 'succeeded' });
	try {
		await flushPromises();
		expect(wrapper.find('.backup-action[aria-busy="true"]').exists()).toBe(false);
		expect(report).not.toHaveBeenCalled();
	} finally {
		wrapper.unmount();
	}
});

it('reads and follows an active restore over HTTP until completion while the state channel is unavailable', async () => {
	vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
	const { wrapper, report, status } = render(job, false);
	try {
		await flushPromises();
		expect(wrapper.get('.backup-action[aria-busy="true"]').text()).toBe('Restore');
		status.mockResolvedValue({ job: { ...job, state: 'succeeded' } });
		await vi.advanceTimersByTimeAsync(1000);
		await flushPromises();
		expect(wrapper.find('.backup-action[aria-busy="true"]').exists()).toBe(false);
		expect(report).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ code: 'BACKUP_RESTORED' }));
		await vi.advanceTimersByTimeAsync(5000);
		expect(status).toHaveBeenCalledTimes(2);
	} finally {
		wrapper.unmount();
	}
});

it('clears a previous active restore when the restarted host reports that it has no job', async () => {
	const previous = Promise.withResolvers<Job>();
	const { wrapper, update, report } = render(previous.promise);
	try {
		await flushPromises();
		update(job);
		await flushPromises();
		expect(wrapper.find('.backup-action[aria-busy="true"]').exists()).toBe(true);
		update(null);
		previous.resolve(job);
		await flushPromises();
		expect(wrapper.find('.backup-action[aria-busy="true"]').exists()).toBe(false);
		expect(report).not.toHaveBeenCalled();
	} finally {
		previous.resolve(job);
		wrapper.unmount();
	}
});

it('rechecks an uncertain restore while an older status read is in flight', async () => {
	const previous = Promise.withResolvers<Job | null>();
	const restore = vi.fn().mockRejectedValue(new TypeError('connection interrupted after submission'));
	const { wrapper, status } = render(previous.promise, false, {
		preview: async () => ({ token: job.id, tables: [], installs: [] }),

		restore,
	});
	try {
		status.mockResolvedValue({ job });
		const file = wrapper.get('input[type=file]');
		Object.defineProperty(file.element, 'files', {
			value: [new File(['{"format":1,"payload":"AA=="}'], 'backup.json')],
		});
		await file.trigger('change');
		await wrapper.get('input[autocomplete=off]').setValue('backup password');
		await wrapper.findAll('.backup-action')[1]!.trigger('click');
		await flushPromises();
		const confirm = document.querySelector<HTMLButtonElement>(
			'.backup-dialog .ui-dialog__footer button:last-child',
		);
		expect(confirm?.textContent).toBe('Restore');
		confirm!.click();
		await flushPromises();
		expect(restore).toHaveBeenCalledOnce();
		expect(status).toHaveBeenCalledTimes(2);
		previous.resolve(null);
		await flushPromises();
		expect(wrapper.get('.backup-action[aria-busy="true"]').text()).toBe('Restore');
	} finally {
		previous.resolve(null);
		wrapper.unmount();
	}
});

it('previews a valid archive larger than the default JSON request limit', async () => {
	const preview = vi.fn<BackupApi['preview']>().mockResolvedValue({ token: job.id, tables: [], installs: [] });
	const { wrapper, report } = render(null, false, { preview, restore: vi.fn() });
	try {
		const payload = 'A'.repeat(3 * 1024 * 1024);
		const file = wrapper.get('input[type=file]');
		Object.defineProperty(file.element, 'files', {
			value: [new File([JSON.stringify({ format: 1, payload })], 'backup.json')],
		});
		await file.trigger('change');
		await wrapper.get('input[autocomplete=off]').setValue('backup password');
		await wrapper.findAll('.backup-action')[1]!.trigger('click');
		await flushPromises();
		expect(preview).toHaveBeenCalledOnce();
		expect(preview.mock.calls[0]?.[0].payload.length).toBe(payload.length);
		expect(report).not.toHaveBeenCalled();
	} finally {
		wrapper.unmount();
	}
});
