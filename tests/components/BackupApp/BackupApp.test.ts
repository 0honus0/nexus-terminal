import { afterEach, expect, it, vi } from 'vitest';
import { flushPromises, mount } from '@vue/test-utils';
import { createI18n } from 'vue-i18n';
import { authMessages } from '../../../frontend/platform/auth/auth-api.js';
import { appMessages } from '../../../frontend/shell/startup/app-messages.js';
import BackupApp from '../../../frontend/app/backup/BackupApp.vue';
import type { BackupApi } from '../../../frontend/app/backup/backup-api.js';
import type { StateClient } from '../../../frontend/platform/state/state-api.js';
import type { BackupStatusSchema } from '../../../frontend/app/backup/backup-http-types.js';
import type { z } from 'zod';

type Job = z.infer<typeof BackupStatusSchema>;
const job: Job = { id: '00000000-0000-4000-8000-000000000001', state: 'restoring' };

function render(
	initial: Job | null | Promise<Job | null> = null,
	live = true,
	operations?: Partial<Pick<BackupApi, 'exportFile' | 'preview' | 'restore'>>,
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
		expect(wrapper.get('.backup-action[aria-busy="true"]').text()).toBe('Preview restore');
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
		expect(wrapper.get('.backup-action[aria-busy="true"]').text()).toBe('Preview restore');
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

async function submitRestore(wrapper: ReturnType<typeof render>['wrapper']) {
	const file = wrapper.get('input[type=file]');
	Object.defineProperty(file.element, 'files', {
		value: [new File(['{"format":1,"payload":"AA=="}'], 'backup.json')],
	});
	await file.trigger('change');
	await wrapper.get('input[autocomplete=off]').setValue('backup password');
	await wrapper.findAll('.backup-action')[1]!.trigger('click');
	await flushPromises();
	const confirm = document.querySelector<HTMLButtonElement>(
		'.backup-dialog [data-ui-part="dialog-footer"] [data-ui="button"]:last-child',
	);
	expect(confirm?.textContent).toBe('Overwrite and restore');
	confirm!.click();
	await flushPromises();
}

it('lists affected plugins once, warns about empty tables and accepts only an explicit confirmation', async () => {
	const accepted = Promise.withResolvers<Job>();
	const restore = vi.fn(() => accepted.promise);
	const { wrapper } = render(null, true, {
		preview: async () => ({
			token: job.id,
			tables: [
				{ pluginId: 'example-plugin', table: 'history', rows: 0 },
				{ pluginId: 'example-plugin', table: 'config', rows: 1 },
				{ pluginId: 'another-plugin', table: 'config', rows: 5 },
			],
		}),

		restore,
	});
	try {
		const file = wrapper.get('input[type=file]');
		Object.defineProperty(file.element, 'files', {
			value: [new File(['{"format":1,"payload":"AA=="}'], 'backup.json')],
		});
		await file.trigger('change');
		await wrapper.get('input[autocomplete=off]').setValue('backup password');
		const preview = wrapper.findAll('.backup-action')[1]!;
		await preview.trigger('click');
		await flushPromises();
		const dialog = document.querySelector('.backup-dialog')!;
		expect(document.activeElement).toBe(dialog.querySelector('.backup-dialog__warning'));
		const lists = dialog.querySelectorAll('ul');
		expect(Array.from(lists[0]!.children, (node) => node.textContent)).toEqual([
			'example-plugin',
			'another-plugin',
		]);
		expect(lists[1]!.children[0]?.textContent).toContain('history');
		expect(lists[1]!.children[0]?.textContent).toContain('0 rows');
		expect(lists[1]!.children[0]?.textContent).toContain('Empty after restore');
		expect(lists[1]!.children[1]?.textContent).not.toContain('Empty after restore');
		dialog.querySelector<HTMLButtonElement>('footer button')!.click();
		await flushPromises();
		expect(restore).not.toHaveBeenCalled();
		await preview.trigger('click');
		await flushPromises();
		document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
		await flushPromises();
		expect(document.querySelector('.backup-dialog')).toBeNull();
		expect(restore).not.toHaveBeenCalled();
		await preview.trigger('click');
		await flushPromises();
		const confirm = document.querySelector<HTMLButtonElement>('.backup-dialog footer button:last-child')!;
		confirm.click();
		confirm.click();
		await flushPromises();
		expect(restore).toHaveBeenCalledOnce();
	} finally {
		accepted.resolve(job);
		wrapper.unmount();
	}
});

it.each([
	['the same job finished', { ...job, state: 'succeeded' }],
	['the host restarted', null],
	['another job finished', { id: '00000000-0000-4000-8000-000000000002', state: 'succeeded' }],
] as const)('ignores a late restore acceptance after %s even when the status recheck fails', async (_, latest) => {
	const accepted = Promise.withResolvers<Job>();
	const restore = vi.fn(() => accepted.promise);
	const { wrapper, status, update, report } = render(null, true, {
		preview: async () => ({ token: job.id, tables: [] }),

		restore,
	});
	try {
		await submitRestore(wrapper);
		expect(restore).toHaveBeenCalledOnce();
		status.mockRejectedValueOnce(new TypeError('status unavailable'));
		update(latest);
		accepted.resolve(job);
		await flushPromises();
		expect(status).toHaveBeenCalledTimes(2);
		expect(wrapper.find('.backup-action[aria-busy="true"]').exists()).toBe(false);
		if (latest?.id === job.id)
			expect(report).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ code: 'BACKUP_RESTORED' }));
		else expect(report).not.toHaveBeenCalled();
	} finally {
		accepted.resolve(job);
		wrapper.unmount();
	}
});

it('an earlier HTTP snapshot cannot hide an accepted restore while the state channel is offline', async () => {
	const previous = Promise.withResolvers<Job | null>();
	const accepted = Promise.withResolvers<Job>();
	const { wrapper, status } = render(previous.promise, false, {
		preview: async () => ({ token: job.id, tables: [] }),

		restore: () => accepted.promise,
	});
	try {
		await submitRestore(wrapper);
		status.mockRejectedValueOnce(new TypeError('status unavailable'));
		previous.resolve(null);
		await flushPromises();
		accepted.resolve(job);
		await flushPromises();
		expect(status).toHaveBeenCalledTimes(2);
		expect(wrapper.get('.backup-action[aria-busy="true"]').text()).toBe('Preview restore');
	} finally {
		previous.resolve(null);
		accepted.resolve(job);
		wrapper.unmount();
	}
});

it('rechecks an uncertain restore while an older status read is in flight', async () => {
	const previous = Promise.withResolvers<Job | null>();
	const restore = vi.fn().mockRejectedValue(new TypeError('connection interrupted after submission'));
	const { wrapper, status } = render(previous.promise, false, {
		preview: async () => ({ token: job.id, tables: [] }),

		restore,
	});
	try {
		status.mockResolvedValue({ job });
		await submitRestore(wrapper);
		expect(restore).toHaveBeenCalledOnce();
		expect(status).toHaveBeenCalledTimes(2);
		previous.resolve(null);
		await flushPromises();
		expect(wrapper.get('.backup-action[aria-busy="true"]').text()).toBe('Preview restore');
	} finally {
		previous.resolve(null);
		wrapper.unmount();
	}
});

it('previews a valid archive larger than the default JSON request limit', async () => {
	const preview = vi.fn<BackupApi['preview']>().mockResolvedValue({ token: job.id, tables: [] });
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

it('refreshes status immediately after switching state sources and ignores previous results', async () => {
	const previous = Promise.withResolvers<Job | null>();
	const { wrapper, status, update, report } = render(previous.promise);
	try {
		status.mockResolvedValue({ job });
		await wrapper.setProps({ state: undefined });
		await flushPromises();
		expect(status).toHaveBeenCalledTimes(2);
		previous.resolve(null);
		update({ ...job, state: 'succeeded' });
		await flushPromises();
		expect(wrapper.get('.backup-action[aria-busy="true"]').text()).toBe('Preview restore');
		expect(report).not.toHaveBeenCalled();
	} finally {
		previous.resolve(null);
		wrapper.unmount();
	}
});

it('does not download a late export after the backup page closes', async () => {
	const pending = Promise.withResolvers<Awaited<ReturnType<BackupApi['exportFile']>>>();
	const exportFile = vi.fn(() => pending.promise);
	const { wrapper, report } = render(null, false, { exportFile });
	await wrapper.get('input[autocomplete=new-password]').setValue('backup password');
	await wrapper.findAll('.backup-action')[0]!.trigger('click');
	wrapper.unmount();
	expect(exportFile).toHaveBeenCalledOnce();
	const createObjectURL = vi.fn(() => 'blob:backup');
	vi.stubGlobal(
		'URL',
		class extends URL {
			static createObjectURL = createObjectURL;
			static revokeObjectURL = vi.fn();
		},
	);
	const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});
	try {
		pending.resolve({ format: 1, payload: 'AA==' });
		await flushPromises();
		expect(createObjectURL).not.toHaveBeenCalled();
		expect(click).not.toHaveBeenCalled();
		expect(report).not.toHaveBeenCalled();
	} finally {
		vi.unstubAllGlobals();
	}
});
