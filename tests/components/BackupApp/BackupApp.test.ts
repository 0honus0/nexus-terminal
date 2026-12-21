import { CodedError } from '../../../frontend/infra/errors/error-api.js';
import { afterEach, expect, it, vi } from 'vitest';
import { flushPromises, mount } from '@vue/test-utils';
import { createI18n } from 'vue-i18n';
import { authMessages } from '../../../frontend/system/auth/auth-api.js';
import { appMessages } from '../../fixtures/app-messages.js';
import BackupApp from '../../../frontend/app/backup/BackupApp.vue';
import type { BackupApi } from '../../../frontend/app/backup/backup-service.js';
import { shallowRef } from 'vue';
import {
	PluginStateClient,
	type StateClientSource,
} from '../../../frontend/plugin/services/plugin-state-client-api.js';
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
	const source = shallowRef<ReturnType<StateClientSource>>(
		live
			? {
					subscribe(_topic, _schema, observer) {
						update = (value) => observer.updated(_schema.parse({ job: value }));
						return () => {};
					},
				}
			: undefined,
	);
	const state = new PluginStateClient('@nexus-terminal/backup', new AbortController().signal, () => source.value, {
		report,
	});
	const wrapper = mount(BackupApp, {
		attachTo: document.body,
		props: { api, state, log: { report } },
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
	return { wrapper, update, report, status, source };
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
			token: '00000000-0000-4000-8000-000000000003',
			jobId: job.id,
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
		preview: async () => ({ token: '00000000-0000-4000-8000-000000000003', jobId: job.id, tables: [] }),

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
		preview: async () => ({ token: '00000000-0000-4000-8000-000000000003', jobId: job.id, tables: [] }),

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
		preview: async () => ({ token: '00000000-0000-4000-8000-000000000003', jobId: job.id, tables: [] }),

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
	const preview = vi
		.fn<BackupApi['preview']>()
		.mockResolvedValue({ token: '00000000-0000-4000-8000-000000000003', jobId: job.id, tables: [] });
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
	const { wrapper, status, update, report, source } = render(previous.promise);
	try {
		status.mockResolvedValue({ job });
		source.value = undefined;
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

it.each(['BACKUP_PREVIEW_EXPIRED', 'BACKUP_RESTORE_PLAN_CHANGED'])(
	'discards a rejected plan and requires another preview on %s',
	async (code) => {
		const restore = vi.fn().mockRejectedValue(new CodedError(code));
		const preview = vi
			.fn()
			.mockResolvedValue({ token: '00000000-0000-4000-8000-000000000003', jobId: job.id, tables: [] });
		const { wrapper, report } = render(null, true, { preview, restore });
		try {
			await submitRestore(wrapper);
			expect(document.querySelector('.backup-dialog')).toBeNull();
			expect(report).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ code, userVisible: true }));
			expect(wrapper.get<HTMLInputElement>('input[autocomplete=off]').element.value).toBe('backup password');
			const opener = wrapper.findAll('.backup-action')[1]!;
			expect(opener.attributes('disabled')).toBeUndefined();
			await opener.trigger('click');
			await flushPromises();
			expect(preview).toHaveBeenCalledTimes(2);
			expect(document.querySelector('.backup-dialog')).not.toBeNull();
			expect(restore).toHaveBeenCalledOnce();
		} finally {
			wrapper.unmount();
		}
	},
);

const previewToken = '00000000-0000-4000-8000-000000000003';
const restorePlan = { token: previewToken, jobId: job.id, tables: [] };
it.each(['succeeded', 'failed'] as const)(
	'reconciles a lost response with this preview’s %s job only once',
	async (state) => {
		const restore = vi.fn().mockRejectedValue(new TypeError('connection closed'));
		const { wrapper, report, status, update } = render(null, true, {
			preview: async () => restorePlan,

			restore,
		});
		try {
			const finished = { ...job, state };
			status.mockResolvedValue({ job: finished });
			await submitRestore(wrapper);
			expect(document.querySelector('.backup-dialog')).toBeNull();
			update(finished);
			update(job);
			expect(restore).toHaveBeenCalledOnce();
			expect(report).toHaveBeenCalledExactlyOnceWith(
				expect.objectContaining({ code: state === 'succeeded' ? 'BACKUP_RESTORED' : 'BACKUP_RESTORE_FAILED' }),
			);
		} finally {
			wrapper.unmount();
		}
	},
);
it.each(['other', 'empty', 'unavailable'])(
	'treats %s status after a lost response as unknown and never resends',
	async (kind) => {
		const restore = vi.fn().mockRejectedValue(new TypeError('connection closed'));
		const { wrapper, report, status, update } = render(null, true, {
			preview: async () => restorePlan,

			restore,
		});
		try {
			if (kind === 'unavailable') status.mockRejectedValue(new TypeError('offline'));
			else status.mockResolvedValue({ job: kind === 'empty' ? null : { id: previewToken, state: 'succeeded' } });
			await submitRestore(wrapper);
			expect(document.querySelector('.backup-dialog')).toBeNull();
			expect(report).toHaveBeenCalledExactlyOnceWith(
				expect.objectContaining({ code: 'BACKUP_RESTORE_UNCONFIRMED', level: 'warn' }),
			);
			update({ ...job, state: 'succeeded' });
			update({ ...job, state: 'succeeded' });
			expect(report).toHaveBeenCalledTimes(2);
			expect(report).toHaveBeenLastCalledWith(expect.objectContaining({ code: 'BACKUP_RESTORED' }));
			expect(restore).toHaveBeenCalledOnce();
		} finally {
			wrapper.unmount();
		}
	},
);
it('accepts a matching live completion before the restore receipt is lost', async () => {
	const receipt = Promise.withResolvers<Job>();
	const { wrapper, report, status, update } = render(null, true, {
		preview: async () => restorePlan,

		restore: () => receipt.promise,
	});
	try {
		await submitRestore(wrapper);
		status.mockRejectedValue(new TypeError('offline'));
		update({ ...job, state: 'succeeded' });
		receipt.reject(new TypeError('connection closed'));
		await flushPromises();
		expect(report).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ code: 'BACKUP_RESTORED' }));
		expect(document.querySelector('.backup-dialog')).toBeNull();
	} finally {
		wrapper.unmount();
	}
});

it.each(['succeeded', 'failed'] as const)(
	'stops waiting for an outstanding HTTP receipt only when its own job has %s',
	async (state) => {
		let receipt!: AbortSignal;
		const restore = vi.fn(
			(_file, _password, _token, signal: AbortSignal) =>
				new Promise<Job>((_resolve, reject) => {
					receipt = signal;
					signal.addEventListener('abort', () => reject(signal.reason), { once: true });
				}),
		);
		const { wrapper, report, update } = render(null, true, {
			preview: async () => restorePlan,

			restore,
		});
		try {
			await submitRestore(wrapper);
			update({ ...job, id: previewToken, state: 'succeeded' });
			update(null);
			update(job);
			await flushPromises();
			expect(receipt.aborted).toBe(false);
			expect(document.querySelector('.backup-dialog')).not.toBeNull();
			expect(report).not.toHaveBeenCalled();
			update({ ...job, state });
			await flushPromises();
			expect(receipt.aborted).toBe(true);
			expect(document.querySelector('.backup-dialog')).toBeNull();
			const input = wrapper.get<HTMLInputElement>('input[autocomplete=off]').element;
			expect(input.disabled).toBe(false);
			expect(input.value).toBe('');
			update({ ...job, state });
			expect(restore).toHaveBeenCalledOnce();
			expect(report).toHaveBeenCalledExactlyOnceWith(
				expect.objectContaining({ code: state === 'succeeded' ? 'BACKUP_RESTORED' : 'BACKUP_RESTORE_FAILED' }),
			);
		} finally {
			wrapper.unmount();
		}
	},
);

it.each(['unrelated', 'restoring'] as const)(
	'checks %s status when a restore receipt times out without replay',
	async (state) => {
		const deadline = new AbortController();
		const actual = AbortSignal.timeout.bind(AbortSignal);
		const timeout = vi
			.spyOn(AbortSignal, 'timeout')
			.mockImplementation((ms) => (ms === 300_000 ? deadline.signal : actual(ms)));
		const restore = vi.fn(
			(_file, _password, _token, signal: AbortSignal) =>
				new Promise<Job>((_resolve, reject) => {
					signal.addEventListener('abort', () => reject(signal.reason), { once: true });
				}),
		);
		const { wrapper, report, status, update } = render(null, true, {
			preview: async () => restorePlan,

			restore,
		});
		try {
			await submitRestore(wrapper);
			status.mockResolvedValue({
				job: state === 'restoring' ? job : { ...job, id: previewToken, state: 'succeeded' },
			});
			deadline.abort(new DOMException('Receipt timed out', 'TimeoutError'));
			await flushPromises();
			expect(document.querySelector('.backup-dialog')).toBeNull();
			const input = wrapper.get<HTMLInputElement>('input[autocomplete=off]').element;
			expect(input.disabled).toBe(state === 'restoring');
			expect(input.value).toBe('');
			expect(status).toHaveBeenCalledTimes(2);
			if (state === 'restoring') expect(report).not.toHaveBeenCalled();
			else
				expect(report).toHaveBeenCalledExactlyOnceWith(
					expect.objectContaining({ code: 'BACKUP_RESTORE_UNCONFIRMED', level: 'warn' }),
				);
			update({ ...job, state: 'succeeded' });
			await flushPromises();
			expect(input.disabled).toBe(false);
			expect(report).toHaveBeenCalledTimes(state === 'restoring' ? 1 : 2);
			expect(report).toHaveBeenLastCalledWith(expect.objectContaining({ code: 'BACKUP_RESTORED' }));
			expect(restore).toHaveBeenCalledOnce();
		} finally {
			wrapper.unmount();
			timeout.mockRestore();
		}
	},
);

it('ends only the outstanding receipt on unmount without warning or retry', async () => {
	let receipt!: AbortSignal;
	const restore = vi.fn(
		(_file, _password, _token, signal: AbortSignal) =>
			new Promise<Job>((_resolve, reject) => {
				receipt = signal;
				signal.addEventListener('abort', () => reject(signal.reason), { once: true });
			}),
	);
	const { wrapper, report, status } = render(null, true, {
		preview: async () => restorePlan,

		restore,
	});
	await submitRestore(wrapper);
	expect(receipt.aborted).toBe(false);
	wrapper.unmount();
	await flushPromises();
	expect(receipt.aborted).toBe(true);
	expect(status).toHaveBeenCalledOnce();
	expect(report).not.toHaveBeenCalled();
	expect(restore).toHaveBeenCalledOnce();
});
