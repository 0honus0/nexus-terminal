<script setup lang="ts">
	import { computed, onScopeDispose, ref, useId, watch } from 'vue';
	import { Copy, Ellipsis, Globe, Pencil, Plus, RotateCw, ShieldCheck, Trash2 } from '@lucide/vue';
	import { useI18n } from 'vue-i18n';
	import type { LogApi } from '../../platform/log/log-api.js';
	import type { MarketplaceRepository } from './marketplace-catalog-types.js';
	import { MarketplaceAddRepositorySchema, MarketplaceUpdateRepositorySchema } from './marketplace-http-types.js';
	import { UiButton, UiDialog, UiDropdownMenu, UiField, UiInput } from '../../ui/ui-components-api.js';
	import type { MarketplaceDesktopApi } from './marketplace-desktop-api.js';

	const { api, repositories, minimized, log, pending, change } = defineProps<{
		api: MarketplaceDesktopApi;
		pending?: string;
		change(action: string, operation: () => Promise<unknown>): Promise<boolean>;
		repositories: readonly MarketplaceRepository[];
		minimized: boolean;
		log: Pick<LogApi, 'report'>;
	}>();
	const { t } = useI18n({ useScope: 'global' });
	const url = defineModel<string>('url', { required: true });
	const editing = ref<MarketplaceRepository>();
	const removing = ref<MarketplaceRepository>();
	const formId = useId();
	const manualCopy = ref<string>();
	const actions = computed(() => [
		{ id: 'copy', label: t('marketplace.copyRepositoryURL'), icon: Copy },
		{ id: 'edit', label: t('marketplace.editRepositoryTitle'), icon: Pencil },
		{
			id: 'remove',
			label: t('marketplace.removeRepositoryTitle'),
			icon: Trash2,
			tone: 'danger' as const,
			separatorBefore: true,
		},
	]);

	let disposed = false;

	onScopeDispose(() => {
		disposed = true;
	});
	watch(
		() => minimized,
		(hidden) => {
			if (hidden) {
				editing.value = undefined;
				removing.value = undefined;
			}
		},
	);

	function report(code: string): void {
		log.report({ source: 'marketplace', code, level: 'error', userVisible: true });
	}

	function addressParts(value: string): string[] {
		try {
			const { host, pathname } = new URL(value);
			const offset = pathname.lastIndexOf('/');
			return [host + pathname.slice(0, offset), pathname.slice(offset)];
		} catch {
			return [value];
		}
	}

	async function runAction(repo: MarketplaceRepository, action: string): Promise<void> {
		if (pending || disposed || minimized) return;
		if (action === 'edit') editing.value = { ...repo };
		if (action === 'remove') removing.value = repo;
		if (action !== 'copy') return;
		try {
			await navigator.clipboard.writeText(repo.url);
		} catch {
			if (disposed || minimized) return;
			manualCopy.value = repo.id;
			report('MARKETPLACE_REPOSITORY_COPY_FAILED');
			return;
		}
		if (disposed || minimized) return;
		manualCopy.value = undefined;
		log.report({
			source: 'marketplace',
			code: 'MARKETPLACE_REPOSITORY_URL_COPIED',
			level: 'info',
			userVisible: true,
		});
	}

	async function add(): Promise<void> {
		const input = MarketplaceAddRepositorySchema.safeParse({ url: url.value.trim() });
		if (!input.success) return report('MARKETPLACE_REPOSITORY_URL_INVALID');
		await change('add', () => api.saveRepository(input.data));
	}

	async function save(): Promise<void> {
		const record = editing.value;
		if (!record) return;
		const parsed = MarketplaceUpdateRepositorySchema.safeParse({
			repositoryId: record.id,
			label: record.label,
			url: record.url.trim(),
		});
		if (!parsed.success) return report('MARKETPLACE_REPOSITORY_EDIT_INVALID');
		const saved = await change('edit', () => api.saveRepository({ id: record.id, ...parsed.data }));
		if (saved && !disposed && editing.value === record) editing.value = undefined;
	}

	async function remove(id: string): Promise<void> {
		const removed = await change('remove', () => api.removeRepository(id));
		if (removed && !disposed && removing.value?.id === id) removing.value = undefined;
	}
</script>

<template>
	<section class="marketplace-repositories" :aria-label="t('marketplace.repositories')">
		<form class="repository-add" @submit.prevent="add">
			<UiInput
				v-model="url"
				class="repository-add__input"
				type="url"
				required
				:aria-label="t('marketplace.repositoryURL')"
				:placeholder="t('marketplace.repositoryURL')"
				:disabled="!!pending"
			>
				<template #leading>
					<Globe :size="15" :stroke-width="1.9" aria-hidden="true" />
				</template>
			</UiInput>
			<UiButton
				class="repository-add__submit"
				:class="{ 'is-ready': url.trim().length > 0 }"
				type="submit"
				appearance="soft"
				tone="primary"
				:aria-label="t('marketplace.addRepository')"
				:title="t('marketplace.addRepository')"
				:disabled="!!pending"
				:loading="pending === 'add'"
				loading-animation="spinner"
			>
				<Plus :size="15" aria-hidden="true" />
				<span>{{ t('marketplace.addRepository') }}</span>
			</UiButton>
		</form>

		<h2 class="repository-heading">{{ t('marketplace.subscribedRepositories') }}</h2>

		<ul v-if="repositories.length" class="repository-list">
			<li v-for="repo in repositories" :key="repo.id" class="repository-row">
				<span class="repository-row__icon" :class="{ 'is-official': repo.official }" aria-hidden="true">
					<component :is="repo.official ? ShieldCheck : Globe" :size="20" :stroke-width="1.85" />
				</span>
				<div class="repository-row__body" data-ui-selection="text">
					<div class="repository-row__title">
						<strong>{{ repo.label }}</strong>
						<span v-if="repo.official" class="repository-row__badge">
							{{ t('marketplace.officialRepository') }}
						</span>
					</div>
					<span v-if="manualCopy === repo.id" class="repository-manual" dir="ltr">{{ repo.url }}</span>
					<span v-else class="repository-address" dir="ltr" role="group" :aria-label="repo.url">
						<span v-for="(part, i) in addressParts(repo.url)" :key="i" aria-hidden="true">{{ part }}</span>
					</span>
				</div>
				<div class="repository-row__actions">
					<UiButton
						class="repository-refresh-btn"
						appearance="soft"
						density="compact"
						:disabled="!!pending"
						:loading="pending === 'refresh:' + repo.id"
						:aria-label="t('marketplace.refreshRepository', { name: repo.label })"
						@click="change('refresh:' + repo.id, () => api.refreshRepository(repo.id))"
					>
						<RotateCw :size="14" aria-hidden="true" />
					</UiButton>
					<UiDropdownMenu
						transition="fade"
						:items="actions"
						:disabled="!!pending || minimized"
						@select="runAction(repo, $event)"
					>
						<UiButton
							class="repository-more"
							icon-only
							appearance="ghost"
							density="compact"
							:disabled="!!pending"
							:aria-label="t('marketplace.repositoryActions', { name: repo.label })"
						>
							<Ellipsis :size="16" aria-hidden="true" />
						</UiButton>
					</UiDropdownMenu>
				</div>
			</li>
		</ul>
		<p v-else class="repository-empty">{{ t('marketplace.noRepositories') }}</p>
	</section>

	<UiDialog
		:open="!!editing"
		:close-disabled="pending === 'edit'"
		:title="t('marketplace.editRepositoryTitle')"
		:close-label="t('closeApplication')"
		@update:open="(open) => !open && (editing = undefined)"
	>
		<form v-if="editing" :id="formId" class="repository-edit" @submit.prevent="save">
			<UiField :label="t('marketplace.repositoryName')" v-slot="field">
				<UiInput :id="field.id" v-model="editing.label" :disabled="!!pending" required />
			</UiField>
			<UiField :label="t('marketplace.repositoryURL')" v-slot="field">
				<UiInput :id="field.id" v-model="editing.url" type="url" :disabled="!!pending" required />
			</UiField>
		</form>
		<template #footer>
			<UiButton type="submit" :form="formId" tone="primary" :loading="pending === 'edit'">
				{{ t('marketplace.saveRepository') }}
			</UiButton>
		</template>
	</UiDialog>

	<UiDialog
		:open="!!removing"
		:title="t('marketplace.removeRepositoryTitle')"
		:close-label="t('closeApplication')"
		@update:open="(open) => !open && (removing = undefined)"
	>
		<p v-if="removing">{{ t('marketplace.removeRepositoryConfirm', { name: removing.label }) }}</p>
		<template #footer>
			<UiButton tone="danger" :loading="pending === 'remove'" @click="removing && remove(removing.id)">
				{{ t('marketplace.removeRepositoryTitle') }}
			</UiButton>
		</template>
	</UiDialog>
</template>

<style scoped>
	.marketplace-repositories {
		display: flex;
		flex-direction: column;
		padding-top: 12px;
	}
	.repository-add {
		--ui-control-height: 36px;
		display: flex;
		align-items: center;
		gap: 6px;
		padding: 4px 4px 4px 8px;
		margin-bottom: 18px;
		border-radius: 999px;
		background: linear-gradient(
			150deg,
			light-dark(
				color-mix(in srgb, var(--ui-primary) 4%, #ffffff),
				color-mix(in srgb, var(--ui-text) 5%, var(--ui-surface))
			),
			light-dark(
				color-mix(in srgb, var(--ui-primary) 9%, #ffffff),
				color-mix(in srgb, var(--ui-primary) 10%, var(--ui-surface))
			)
		);
		box-shadow:
			var(
				--ui-tile-shadow,
				0 8px 20px -10px light-dark(rgba(48, 36, 84, 0.12), rgba(0, 0, 0, 0.4)),
				0 1px 4px -1px light-dark(rgba(48, 36, 84, 0.05), rgba(0, 0, 0, 0.22))
			),
			inset 0 1px 0 var(--ui-tile-rim, rgba(255, 255, 255, 0.88)),
			inset 0 0 0 1px color-mix(in srgb, var(--ui-primary) 18%, var(--ui-border));
		transition: box-shadow 160ms ease;
	}
	.repository-add:focus-within {
		box-shadow:
			0 4px 12px -4px light-dark(rgba(48, 36, 84, 0.14), rgba(0, 0, 0, 0.42)),
			inset 0 1px 0 var(--ui-tile-rim, rgba(255, 255, 255, 0.92)),
			inset 0 0 0 1.5px color-mix(in srgb, var(--ui-primary) 48%, var(--ui-border)),
			0 0 0 3px color-mix(in srgb, var(--ui-primary) 10%, transparent);
	}
	.repository-add :deep([data-ui='input']) {
		--ui-control-height: 36px;
		flex: 1;
		min-inline-size: 0;
		border-radius: 999px;
		border-color: transparent;
		background: transparent;
		box-shadow: none;
	}
	.repository-add :deep([data-ui='input']:focus-within) {
		border-color: transparent;
		box-shadow: none;
	}
	.repository-add__submit {
		--ui-button-height: 34px;
		--ui-button-radius: 999px;
		--ui-button-padding-inline: 14px;
		--ui-button-gap: 5px;
		--ui-button-font-size: 12.5px;
		--ui-button-font-weight: 640;
		--ui-button-background: color-mix(in srgb, var(--ui-primary) 12%, light-dark(#ffffff, var(--ui-surface)));
		--ui-button-text: var(--ui-primary);
		--ui-button-border: color-mix(in srgb, var(--ui-primary) 20%, transparent);
		--ui-button-background-image: none;
		--ui-button-shadow: none;
		--ui-button-backdrop-filter: none;
		--ui-button-hover-background: color-mix(in srgb, var(--ui-primary) 20%, light-dark(#ffffff, var(--ui-surface)));
		--ui-button-hover-text: var(--ui-primary);
		--ui-button-hover-border: color-mix(in srgb, var(--ui-primary) 30%, transparent);
		--ui-button-hover-shadow: none;
		--ui-button-active-background: color-mix(
			in srgb,
			var(--ui-primary) 26%,
			light-dark(#ffffff, var(--ui-surface))
		);
		--ui-button-active-text: var(--ui-primary);
		flex: none;
		white-space: nowrap;
	}
	.repository-add__submit.is-ready {
		--ui-button-background: color-mix(in srgb, var(--ui-primary) 18%, light-dark(#ffffff, var(--ui-surface)));
		--ui-button-border: color-mix(in srgb, var(--ui-primary) 30%, transparent);
		--ui-button-hover-background: color-mix(in srgb, var(--ui-primary) 26%, light-dark(#ffffff, var(--ui-surface)));
		--ui-button-hover-border: color-mix(in srgb, var(--ui-primary) 40%, transparent);
	}
	.repository-heading {
		margin: 4px 0 6px;
		font-size: 12.5px;
		font-weight: 630;
		color: var(--ui-muted);
		letter-spacing: 0.01em;
	}
	.repository-list {
		margin: 0;
		padding: 0;
		list-style: none;
		display: flex;
		flex-direction: column;
	}
	.repository-row {
		position: relative;
		display: grid;
		grid-template-columns: auto minmax(0, 1fr) auto;
		align-items: center;
		gap: 14px;
		min-inline-size: 0;
		padding: 13px 12px;
		margin: 0 -12px;
		border-radius: 16px;
		transition: background-color 140ms ease;
	}
	.repository-row::after {
		position: absolute;
		inset-inline-start: 70px;
		inset-inline-end: 12px;
		inset-block-end: 0;
		block-size: 1px;
		background: color-mix(in srgb, var(--ui-border) 50%, transparent);
		content: '';
		pointer-events: none;
		transition: opacity 140ms ease;
	}
	.repository-row:last-child::after,
	.repository-row:hover::after {
		opacity: 0;
	}
	.repository-row:hover {
		background: light-dark(
			color-mix(in srgb, #ffffff 74%, transparent),
			color-mix(in srgb, var(--ui-text) 5%, transparent)
		);
	}
	.repository-row__icon {
		display: grid;
		place-items: center;
		inline-size: 44px;
		block-size: 44px;
		flex: none;
		border-radius: 13px;
		background: color-mix(in srgb, var(--ui-text) 7%, var(--ui-background));
		color: var(--ui-muted);
	}
	.repository-row__icon.is-official {
		background:
			radial-gradient(ellipse 90% 70% at 24% 8%, rgba(255, 255, 255, 0.34), transparent 64%),
			linear-gradient(
				148deg,
				light-dark(
						color-mix(in srgb, var(--ui-primary) 82%, #ffffff),
						color-mix(in srgb, var(--ui-primary) 36%, #1d1a2c)
					)
					0%,
				light-dark(var(--ui-primary), color-mix(in srgb, var(--ui-primary) 22%, #151322)) 100%
			);
		border: 1px solid color-mix(in srgb, var(--ui-primary) 34%, transparent);
		color: light-dark(#ffffff, var(--ui-primary));
		box-shadow:
			0 7px 16px -7px light-dark(color-mix(in srgb, var(--ui-primary) 54%, transparent), rgba(0, 0, 0, 0.5)),
			inset 0 1px 0 light-dark(rgba(255, 255, 255, 0.42), rgba(255, 255, 255, 0.14));
	}
	.repository-row__body {
		min-inline-size: 0;
		display: grid;
		gap: 2px;
	}
	.repository-row__title {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 7px;
	}
	.repository-row__title strong {
		font-size: 15px;
		font-weight: 650;
		line-height: 1.3;
	}
	.repository-row__badge {
		padding: 1.5px 7px;
		border-radius: 999px;
		background: color-mix(in srgb, var(--ui-primary) 11%, transparent);
		color: var(--ui-primary);
		font-size: 11px;
		font-weight: 620;
	}
	.repository-manual {
		user-select: all;
		font-size: 12px;
		color: var(--ui-muted);
		word-break: break-all;
	}
	.repository-address {
		display: flex;
		min-inline-size: 0;
		max-inline-size: 100%;
		overflow: hidden;
		font-size: 12px;
		color: var(--ui-muted);
	}
	.repository-address > span {
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.repository-address > span:last-child {
		flex: none;
		max-width: 48%;
	}
	.repository-row__actions {
		display: inline-flex;
		align-items: center;
		gap: 4px;
		flex: none;
	}
	.repository-refresh-btn {
		--ui-button-height: 30px;
		--ui-button-radius: 999px;
		--ui-button-padding-inline: 10px;
		--ui-button-border: transparent;
		--ui-button-shadow: none;
	}
	.repository-row__actions :deep([data-ui='button']) {
		--ui-button-radius: 999px;
	}
	.repository-more {
		--ui-button-height: 30px;
		--ui-button-text: var(--ui-muted);
	}
	.repository-edit {
		display: grid;
		gap: 16px;
	}
	.repository-empty {
		color: var(--ui-muted);
		font-size: 13px;
		margin: 12px 0 0;
	}
	@container (min-width: 760px) {
		.marketplace-repositories {
			padding-top: 16px;
		}
		.repository-add {
			padding: 5px 5px 5px 10px;
			margin-bottom: 22px;
		}
		.repository-add :deep([data-ui='input']) {
			--ui-control-height: 38px;
		}
		.repository-add__submit {
			--ui-button-height: 36px;
			--ui-button-padding-inline: 17px;
			--ui-button-font-size: 13px;
		}
		.repository-heading {
			margin: 2px 0 10px;
		}
		.repository-list {
			display: grid;
			grid-template-columns: repeat(auto-fill, minmax(380px, 1fr));
			gap: 12px 14px;
		}
		.repository-row {
			margin: 0;
			padding: 15px 16px;
			border-radius: calc(var(--ui-tile-radius, 22px) - 2px);
			background: linear-gradient(
				150deg,
				light-dark(
					color-mix(in srgb, var(--ui-primary) 5%, #ffffff),
					color-mix(in srgb, var(--ui-text) 4.5%, var(--ui-surface))
				),
				light-dark(
					color-mix(in srgb, var(--ui-primary) 11%, #ffffff),
					color-mix(in srgb, var(--ui-primary) 12%, var(--ui-surface))
				)
			);
			box-shadow:
				var(
					--ui-tile-shadow,
					0 10px 26px -10px light-dark(rgba(48, 36, 84, 0.14), rgba(0, 0, 0, 0.44)),
					0 2px 6px -1px light-dark(rgba(48, 36, 84, 0.06), rgba(0, 0, 0, 0.24))
				),
				inset 0 1px 0 var(--ui-tile-rim, rgba(255, 255, 255, 0.84)),
				inset 0 0 0 1px color-mix(in srgb, var(--ui-primary) 18%, var(--ui-border));
			transition:
				box-shadow 180ms cubic-bezier(0.22, 1, 0.36, 1),
				transform 180ms cubic-bezier(0.22, 1, 0.36, 1);
		}
		.repository-row::after {
			display: none;
		}
		.repository-row:hover {
			box-shadow:
				var(
					--ui-tile-shadow-hover,
					0 16px 34px -10px light-dark(rgba(48, 36, 84, 0.2), rgba(0, 0, 0, 0.54)),
					0 3px 9px -2px light-dark(rgba(48, 36, 84, 0.08), rgba(0, 0, 0, 0.3))
				),
				inset 0 1px 0 var(--ui-tile-rim, rgba(255, 255, 255, 0.92)),
				inset 0 0 0 1px color-mix(in srgb, var(--ui-primary) 34%, var(--ui-border));
			transform: translateY(-1px);
		}
	}
	@container (min-width: 1180px) {
		.repository-list {
			gap: 14px 16px;
		}
	}
	@container (max-width: 560px) {
		.repository-row {
			gap: 11px;
			padding: 12px 4px;
			margin: 0 -4px;
			border-radius: 14px;
		}
		.repository-row::after {
			inset-inline-start: 59px;
			inset-inline-end: 4px;
		}
	}
</style>
