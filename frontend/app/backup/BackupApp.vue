<script setup lang="ts">
	import { Database, Download, FileJson, ListChecks, Puzzle, TriangleAlert, Upload } from '@lucide/vue';
	import { useTimeoutFn } from '@vueuse/core';
	import { computed, nextTick, onScopeDispose, ref, shallowRef, watch } from 'vue';
	import { useI18n } from 'vue-i18n';
	import type { z } from 'zod';
	import type { LogApi } from '../../platform/log/log-api.js';
	import type { StateClient } from '../../platform/state/state-api.js';
	import { UiButton, UiDialog, UiField, UiInput, UiSection } from '../../ui/ui-components-api.js';
	import { CodedError } from '../../platform/errors/error-api.js';
	import { BackupTargetError } from './backup-types.js';
	import type { BackupApi } from './backup-api.js';
	import {
		backupFileLimit,
		BackupFileSchema,
		BackupJobSchema,
		BackupStatusTopic,
		type BackupPlanSchema,
		type BackupRequirementSchema,
		type BackupStatusSchema,
	} from './backup-http-types.js';
	import './backup.css';

	const { api, log, state } = defineProps<{
		api: BackupApi;
		log: Pick<LogApi, 'report'>;
		state?: Pick<StateClient, 'subscribe'>;
	}>();
	const { t, locale } = useI18n({ useScope: 'global' });
	const lifetime = new AbortController();
	const password = ref('');
	const restorePassword = ref('');
	const file = shallowRef<File>();
	const requirements = shallowRef<z.infer<typeof BackupRequirementSchema>[]>([]);
	watch([file, restorePassword], () => {
		requirements.value = [];
	});
	const fileSize = computed(() => {
		if (!file.value) return '';
		const bytes = file.value.size;
		const unit = bytes < 1024 ? 'byte' : bytes < 1024 ** 2 ? 'kilobyte' : 'megabyte';
		return new Intl.NumberFormat(locale.value, {
			style: 'unit',
			unit,
			maximumFractionDigits: 1,
		}).format(bytes / (unit === 'byte' ? 1 : unit === 'kilobyte' ? 1024 : 1024 ** 2));
	});
	const plan = shallowRef<{ preview: z.infer<typeof BackupPlanSchema>; archive: z.infer<typeof BackupFileSchema> }>();
	const plugins = computed(() => [...new Set(plan.value?.preview.tables.map(({ pluginId }) => pluginId))]);
	const job = shallowRef<z.infer<typeof BackupStatusSchema> | null>(null);
	const statusConfirmed = ref(false);
	const loading = ref<'export' | 'inspect' | 'restore'>();
	const dialog = ref(false);
	const previewButton = shallowRef<InstanceType<typeof UiButton>>();
	watch(dialog, (open) => {
		if (!open) plan.value = undefined;
	});
	const busy = computed(() => !!loading.value || job.value?.state === 'restoring');

	let expectedJobId: string | undefined;
	let pendingReceipt: AbortController | undefined;
	let notifiedJob: string | undefined;
	let statusRead: AbortController | undefined;
	let statusRevision = 0;
	const { start: scheduleStatus, stop: stopStatus } = useTimeoutFn(() => void readStatus(), 1000, {
		immediate: false,
	});
	watch([statusConfirmed, () => job.value?.state], syncStatusRefresh);

	function notifyFinished(next: NonNullable<typeof job.value>): void {
		if (next.state === 'restoring' || notifiedJob === next.id) return;
		if (expectedJobId && next.id !== expectedJobId) return;
		// The host has finished this exact job. A delayed HTTP receipt must
		// not trap the user in a disabled confirmation dialog.
		if (next.id === expectedJobId) pendingReceipt?.abort();
		expectedJobId = undefined;
		notifiedJob = next.id;
		log.report({
			source: 'backup',
			level: next.state === 'succeeded' ? 'info' : 'error',
			code: next.state === 'succeeded' ? 'BACKUP_RESTORED' : (next.error ?? 'BACKUP_RESTORE_FAILED'),
			userVisible: true,
		});
	}

	function accept(next: typeof job.value, accepted = false): void {
		if (lifetime.signal.aborted) return;
		statusRevision++;
		if (!next) {
			job.value = null;
			return;
		}
		const same = job.value?.id === next.id;
		if (same && job.value!.state !== 'restoring') {
			// A fast restore can finish through the state topic before its HTTP response arrives.
			if (accepted) notifyFinished(job.value!);
			return;
		}
		const finished = same && next.state !== 'restoring';
		job.value = next;
		if (finished || accepted || next.id === expectedJobId) notifyFinished(next);
	}

	function syncStatusRefresh(): void {
		if (!lifetime.signal.aborted && !statusRead && !statusConfirmed.value && job.value?.state === 'restoring')
			scheduleStatus();
		else stopStatus();
	}

	async function readStatus(afterSubmission = false): Promise<void> {
		if (lifetime.signal.aborted || (statusRead && !afterSubmission)) return;
		statusRead?.abort();
		const request = new AbortController();
		statusRead = request;
		const signal = AbortSignal.any([lifetime.signal, request.signal, AbortSignal.timeout(10_000)]);
		const revision = statusRevision;
		try {
			const { job: next } = await api.status(signal);
			if (!signal.aborted && revision === statusRevision) accept(next);
		} catch {
			// 状态主题重连后会补上快照，进行中的恢复可继续通过 HTTP 核对。
		} finally {
			if (statusRead === request) {
				statusRead = undefined;
				syncStatusRefresh();
			}
		}
	}

	watch(
		() => state,
		(client, _, onCleanup) => {
			statusConfirmed.value = false;
			let live = true;
			const unsubscribe = client?.subscribe(BackupStatusTopic, BackupJobSchema, {
				updated: ({ job }) => {
					if (!live) return;
					statusConfirmed.value = true;
					accept(job);
				},

				unconfirmed: () => {
					if (!live) return;
					statusConfirmed.value = false;
					void readStatus();
				},
			});
			onCleanup(() => {
				live = false;
				unsubscribe?.();
				statusRead?.abort();
				statusRead = undefined;
			});
			void readStatus();
		},
		{ immediate: true },
	);
	onScopeDispose(() => lifetime.abort());

	async function run(kind: NonNullable<typeof loading.value>, operation: () => Promise<void>): Promise<void> {
		if (busy.value) return;
		loading.value = kind;
		try {
			await operation();
		} catch (cause) {
			if (lifetime.signal.aborted) return;
			if (cause instanceof BackupTargetError) requirements.value = cause.problem.details;
			log.report({
				source: 'backup',
				level: 'error',
				code: cause instanceof CodedError ? cause.code : 'BACKUP_REQUEST_FAILED',
				userVisible: true,
			});
			if (kind === 'restore') {
				if (
					cause instanceof CodedError &&
					(cause.code === 'BACKUP_PREVIEW_EXPIRED' ||
						cause.code === 'BACKUP_RESTORE_PLAN_CHANGED' ||
						cause instanceof BackupTargetError)
				) {
					dialog.value = false;
					// The disabled confirm button may lose focus before the modal closes.
					void nextTick(() => {
						if (document.activeElement === document.body) restorePreviewFocus();
					});
				}
				void readStatus(true);
			}
		} finally {
			if (!lifetime.signal.aborted) loading.value = undefined;
		}
	}

	function choose(event: Event): void {
		file.value = (event.target as HTMLInputElement).files?.[0];
		plan.value = undefined;
	}

	async function exportFile(): Promise<void> {
		await run('export', async () => {
			const archive = await api.exportFile(password.value, lifetime.signal);
			lifetime.signal.throwIfAborted();
			password.value = '';
			const url = URL.createObjectURL(new Blob([JSON.stringify(archive)], { type: 'application/json' }));
			try {
				const link = document.createElement('a');
				link.href = url;
				link.download = 'nexus-backup.json';
				link.click();
			} finally {
				setTimeout(() => URL.revokeObjectURL(url), 0);
			}
			log.report({ source: 'backup', level: 'info', code: 'BACKUP_EXPORTED', userVisible: true });
		});
	}

	async function inspect(): Promise<void> {
		await run('inspect', async () => {
			if (!file.value) return;
			requirements.value = [];
			if (file.value.size > backupFileLimit) throw new CodedError('BACKUP_TOO_LARGE');
			const contents = await file.value.text();
			lifetime.signal.throwIfAborted();
			let fileData: unknown;
			try {
				fileData = JSON.parse(contents);
			} catch {
				throw new CodedError('BACKUP_FILE_INVALID');
			}
			const result = BackupFileSchema.safeParse(fileData);
			if (!result.success) throw new CodedError('BACKUP_FILE_INVALID');
			const preview = await api.preview(result.data, restorePassword.value, lifetime.signal);
			lifetime.signal.throwIfAborted();
			plan.value = { preview, archive: result.data };
			dialog.value = true;
		});
	}

	async function restore(): Promise<void> {
		await run('restore', async () => {
			const selection = plan.value;
			if (!selection) return;
			statusRead?.abort();
			const revision = statusRevision;
			const { jobId, token } = selection.preview;
			expectedJobId = jobId;
			const receipt = new AbortController();
			pendingReceipt = receipt;
			let next: z.infer<typeof BackupStatusSchema>;
			try {
				// The host rechecks its five-minute preview lifetime after decoding
				// the entire request. Bound this receipt, never the accepted job.
				const signal = AbortSignal.any([lifetime.signal, receipt.signal, AbortSignal.timeout(300_000)]);
				next = await api.restore(selection.archive, restorePassword.value, token, signal);
				lifetime.signal.throwIfAborted();
				if (next.id !== jobId) throw new CodedError('BACKUP_REQUEST_FAILED');
			} catch (cause) {
				if (lifetime.signal.aborted) return;
				if (cause instanceof CodedError && cause.code !== 'BACKUP_REQUEST_FAILED') {
					expectedJobId = undefined;
					throw cause;
				}
				// A lost receipt is not a rejection. Consume this confirmation, then
				// reconcile only its pre-assigned job, never a previous global success.
				dialog.value = false;
				restorePassword.value = '';
				plan.value = undefined;
				if (notifiedJob !== jobId && job.value?.id !== jobId) await readStatus(true);
				if (!lifetime.signal.aborted && notifiedJob !== jobId && job.value?.id !== jobId)
					log.report({
						source: 'backup',
						level: 'warn',
						code: 'BACKUP_RESTORE_UNCONFIRMED',
						userVisible: true,
					});
				return;
			} finally {
				pendingReceipt = undefined;
			}
			// 受理响应可能晚于重启后的空快照或下一次恢复，保留新状态并重新核对。
			if (revision === statusRevision || job.value?.id === next.id) accept(next, true);
			dialog.value = false;
			restorePassword.value = '';
			plan.value = undefined;
			void readStatus(true);
		});
	}

	function restorePreviewFocus(event?: Event): void {
		const button = previewButton.value?.$el as HTMLButtonElement | undefined;
		if (
			dialog.value ||
			lifetime.signal.aborted ||
			!button?.isConnected ||
			button.disabled ||
			button.closest('[inert]')
		)
			return;
		event?.preventDefault();
		button.focus({ preventScroll: true });
	}
</script>

<template>
	<main class="nexus-backup">
		<div class="nexus-backup__sections">
			<UiSection
				class="nexus-backup__panel nexus-backup__panel--export"
				appearance="panel"
				:title="t('backup.tile.export')"
				:aria-label="t('backup.tile.export')"
				:icon="Download"
			>
				<UiField :label="t('auth.password')" v-slot="field">
					<div class="nexus-backup__form-row">
						<UiInput
							:id="field.id"
							v-model="password"
							type="password"
							autocomplete="new-password"
							:disabled="busy"
						/>
						<UiButton
							class="backup-action"
							tone="primary"
							appearance="solid"
							:loading="loading === 'export'"
							:disabled="busy || !password"
							@click="exportFile"
							><template #leading><Download :size="17" aria-hidden="true" /></template
							>{{ t('backup.tile.export') }}</UiButton
						>
					</div>
				</UiField>
			</UiSection>
			<UiSection
				class="nexus-backup__panel"
				appearance="panel"
				:title="t('backup.tile.import')"
				:aria-label="t('backup.tile.import')"
				:icon="Upload"
			>
				<p class="nexus-backup__requirement">{{ t('backup.requiresPlugins') }}</p>
				<ul v-if="requirements.length" role="alert" class="nexus-backup__requirements" data-ui-selection="text">
					<li v-for="({ pluginId, required, installed }, index) in requirements" :key="index">
						{{
							t(installed ? 'backup.wrongVersion' : 'backup.missingPlugin', {
								pluginId,
								required,
								installed,
							})
						}}
					</li>
				</ul>
				<label
					class="nexus-backup__file"
					:data-disabled="busy || undefined"
					:data-selected="!!file || undefined"
					:data-ui-tooltip="file ? t('backup.replaceFile') : t('backup.file')"
				>
					<span class="nexus-backup__file-icon" aria-hidden="true"><FileJson :size="19" /></span>
					<span class="nexus-backup__file-details">
						<strong :title="file?.name">{{ file?.name ?? t('backup.file') }}</strong>
						<span>{{ file ? fileSize : '.json' }}</span>
					</span>
					<span class="nexus-backup__file-action">
						<Upload :size="17" aria-hidden="true" />
						<span v-if="file">{{ t('backup.replaceFile') }}</span>
					</span>
					<input
						type="file"
						name="backup-file"
						accept=".json"
						:aria-label="t('backup.file')"
						:disabled="busy"
						@change="choose"
					/>
				</label>
				<UiField :label="t('auth.password')" v-slot="field">
					<div class="nexus-backup__form-row">
						<UiInput
							:id="field.id"
							v-model="restorePassword"
							type="password"
							autocomplete="off"
							:disabled="busy"
						/>
						<UiButton
							ref="previewButton"
							tone="primary"
							aria-haspopup="dialog"
							class="backup-action"
							:loading="loading === 'inspect' || loading === 'restore' || job?.state === 'restoring'"
							:disabled="busy || !file || !restorePassword"
							@click="inspect"
							><template #leading><ListChecks :size="17" aria-hidden="true" /></template
							>{{ t('backup.preview') }}</UiButton
						>
					</div>
				</UiField>
			</UiSection>
		</div>
		<UiDialog
			v-model:open="dialog"
			class="backup-dialog"
			:title="t('backup.preview')"
			:close-label="t('backup.closeRestore')"
			:close-disabled="loading === 'restore'"
			persistence-key="backup.preview"
			@close-auto-focus="restorePreviewFocus"
		>
			<div v-if="plan" class="backup-dialog__preview" data-ui-selection="text">
				<p class="backup-dialog__warning" tabindex="-1" autofocus>
					<TriangleAlert :size="16" aria-hidden="true" />
					{{ t('backup.restoreWarning') }}
				</p>
				<div v-if="plugins.length" class="backup-dialog__scope">
					<section>
						<h3><Puzzle :size="16" aria-hidden="true" />{{ t('backup.plugins') }}</h3>
						<p class="nexus-backup__requirement">{{ t('backup.requiresPlugins') }}</p>
						<ul>
							<li v-for="plugin in plugins" :key="plugin">{{ plugin }}</li>
						</ul>
					</section>
					<section>
						<h3><Database :size="16" aria-hidden="true" />{{ t('backup.tables') }}</h3>
						<ul>
							<li v-for="entry in plan.preview.tables" :key="entry.pluginId + ':' + entry.table">
								<strong>{{ entry.table }}</strong>
								<span>{{
									t('backup.rows', { pluginId: entry.pluginId, count: entry.rows }, entry.rows)
								}}</span>
								<strong v-if="entry.rows === 0" class="backup-dialog__empty">{{
									t('backup.emptyTable')
								}}</strong>
							</li>
						</ul>
					</section>
				</div>
				<p v-else>{{ t('backup.noTables') }}</p>
			</div>
			<template v-if="plan" #footer>
				<UiButton :disabled="loading === 'restore'" @click="dialog = false">{{ t('backup.cancel') }}</UiButton>
				<UiButton
					class="backup-dialog__confirm"
					appearance="solid"
					tone="danger"
					:disabled="busy"
					:loading="loading === 'restore'"
					@click="restore"
					>{{ t('backup.confirm') }}</UiButton
				>
			</template>
		</UiDialog>
	</main>
</template>
