<script setup lang="ts">
	import { computed, onScopeDispose, ref, useId, watch } from 'vue';
	import { Copy, Ellipsis, Globe, Pencil, Plus, RotateCw, ShieldCheck, Trash2 } from '@lucide/vue';
	import { useI18n } from 'vue-i18n';
	import type { LogApi } from '../../platform/log/log-api.js';
	import type { MarketplaceRepository } from './marketplace-catalog-types.js';
	import { MarketplaceAddRepositorySchema, MarketplaceUpdateRepositorySchema } from './marketplace-http-types.js';
	import {
		UiButton,
		UiDialog,
		UiDropdownMenu,
		UiField,
		UiInput,
		UiList,
		UiListItem,
		UiBadge,
		UiSection,
	} from '../../ui/ui-components-api.js';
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
	const open = defineModel<boolean>('open', { required: true });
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
		const { host, pathname } = new URL(value);
		const offset = pathname.lastIndexOf('/');
		return [host + pathname.slice(0, offset), pathname.slice(offset)];
	}

	async function runAction(repo: MarketplaceRepository, action: string): Promise<void> {
		if (pending || disposed || minimized || !open.value) return;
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
	<UiSection
		class="marketplace-repositories"
		v-model:open="open"
		collapsible
		:title="t('marketplace.repositories')"
		:aria-label="t('marketplace.repositories')"
		:icon="Globe"
	>
		<form class="repository-add" @submit.prevent="add">
			<UiInput
				v-model="url"
				type="url"
				required
				:aria-label="t('marketplace.repositoryURL')"
				:placeholder="t('marketplace.repositoryURL')"
				:disabled="!!pending"
			>
				<template #trailing>
					<UiButton
						class="repository-add__submit"
						type="submit"
						appearance="ghost"
						icon-only
						:aria-label="t('marketplace.addRepository')"
						:title="t('marketplace.addRepository')"
						:disabled="!!pending"
						:loading="pending === 'add'"
						loading-animation="spinner"
					>
						<Plus :size="17" aria-hidden="true" />
					</UiButton>
				</template>
			</UiInput>
		</form>
		<UiList v-if="repositories.length">
			<UiListItem
				v-for="repo in repositories"
				:key="repo.id"
				:title="repo.label"
				:description="repo.url"
				:icon="repo.official ? ShieldCheck : Globe"
			>
				<template v-if="repo.official" #badge
					><UiBadge>{{ t('marketplace.officialRepository') }}</UiBadge></template
				>
				<template #description>
					<span v-if="manualCopy === repo.id" class="repository-manual" dir="ltr">{{ repo.url }}</span>
					<span v-else class="repository-address" dir="ltr" role="group" :aria-label="repo.url">
						<span v-for="(part, i) in addressParts(repo.url)" :key="i" aria-hidden="true">{{ part }}</span>
					</span>
				</template>
				<template #actions>
					<UiButton
						icon-only
						appearance="ghost"
						:disabled="!!pending"
						:loading="pending === 'refresh:' + repo.id"
						:aria-label="t('marketplace.refreshRepository', { name: repo.label })"
						@click="change('refresh:' + repo.id, () => api.refreshRepository(repo.id))"
						><RotateCw :size="16"
					/></UiButton>
					<UiButton
						class="repository-direct"
						icon-only
						appearance="ghost"
						:disabled="!!pending"
						:aria-label="t('marketplace.copyRepositoryURL')"
						@click="runAction(repo, 'copy')"
						><Copy :size="16"
					/></UiButton>
					<UiButton
						class="repository-direct"
						icon-only
						appearance="ghost"
						:disabled="!!pending"
						:aria-label="t('marketplace.editRepository', { name: repo.label })"
						@click="runAction(repo, 'edit')"
						><Pencil :size="16"
					/></UiButton>
					<UiButton
						class="repository-direct"
						icon-only
						appearance="ghost"
						tone="danger"
						:disabled="!!pending"
						:aria-label="t('marketplace.removeRepository', { name: repo.label })"
						@click="runAction(repo, 'remove')"
						><Trash2 :size="16"
					/></UiButton>
					<UiDropdownMenu
						:items="actions"
						:disabled="!!pending || minimized || !open"
						@select="runAction(repo, $event)"
					>
						<UiButton
							class="repository-more"
							icon-only
							appearance="ghost"
							:disabled="!!pending"
							:aria-label="t('marketplace.repositoryActions', { name: repo.label })"
							><Ellipsis :size="18"
						/></UiButton>
					</UiDropdownMenu>
				</template>
			</UiListItem>
		</UiList>
		<p v-else>{{ t('marketplace.noRepositories') }}</p>
	</UiSection>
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
			<UiButton type="submit" :form="formId" tone="primary" :loading="pending === 'edit'">{{
				t('marketplace.saveRepository')
			}}</UiButton>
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
		margin-top: 28px;
	}
	.repository-add {
		--ui-control-height: 38px;
		margin-block: 15px;
	}
	.repository-add :deep([data-ui='input']) {
		padding-inline-end: 3px;
	}
	.repository-add__submit {
		--ui-button-height: calc(var(--ui-control-height) - 8px);
		--ui-button-radius: 6px;
		--ui-button-text: var(--ui-primary);
	}
	.repository-edit {
		display: grid;
		gap: 16px;
	}
	.marketplace-repositories :deep([data-ui-part='list-item-actions'] > [data-ui='button']) {
		--ui-button-border: color-mix(in srgb, var(--ui-muted) 26%, var(--ui-border));
		--ui-button-hover-border: color-mix(in srgb, var(--ui-muted) 52%, var(--ui-border));
		--ui-button-radius: 8px;
	}
	.repository-manual {
		user-select: all;
	}
	.repository-address {
		display: flex;
		font-size: 12px;
	}
	.repository-address > span {
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
	}
	.repository-address > span:last-child {
		flex: none;
		max-width: 48%;
	}
	.marketplace-repositories .repository-more {
		display: none;
	}
	@container (max-width: 560px) {
		.repository-add {
			--ui-control-height: 44px;
		}
	}
	@container (max-width: 460px) {
		.marketplace-repositories .repository-direct {
			display: none;
		}
		.marketplace-repositories .repository-more {
			display: inline-flex;
		}
		.marketplace-repositories :deep([data-ui-part='list-item-actions']) {
			--ui-button-height: 40px;
			flex-wrap: nowrap;
		}
	}
	@container (max-width: 360px) {
		.marketplace-repositories :deep([data-ui='list-item']) {
			--ui-list-item-padding: 12px 8px;
		}
		.marketplace-repositories :deep([data-ui-part='list-item-icon']) {
			display: none;
		}
	}
	p {
		color: var(--ui-muted);
		font-size: 13px;
	}
</style>
