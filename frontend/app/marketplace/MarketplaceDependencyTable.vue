<script setup lang="ts">
	import { useTemplateRef } from 'vue';
	import { useI18n } from 'vue-i18n';
	import { UiBadge, UiButton, UiScrollArea } from '../../ui/components/ui-components-api.js';
	import type { PluginDependencyBlock } from '../../plugin/registry/registry-types.js';

	defineProps<{ rows: readonly PluginDependencyBlock[] }>();
	defineEmits<{ recover: [pluginId: string] }>();
	const { t } = useI18n({ useScope: 'global' });
	const area = useTemplateRef<InstanceType<typeof UiScrollArea>>('area');
	defineExpose({ focus: () => area.value?.focus() });
</script>

<template>
	<UiScrollArea
		ref="area"
		class="marketplace-dependency-table"
		:aria-label="t('marketplace.dependency.table')"
		tabindex="0"
	>
		<table :aria-label="t('marketplace.dependency.table')">
			<colgroup>
				<col />
				<col class="dependency-state" />
				<col class="dependency-action" />
			</colgroup>
			<thead>
				<tr>
					<th scope="col">{{ t('marketplace.dependency.column') }}</th>
					<th scope="col">{{ t('marketplace.dependency.status') }}</th>
					<th scope="col">{{ t('marketplace.dependency.actions') }}</th>
				</tr>
			</thead>
			<tbody>
				<tr v-for="row in rows" :key="row.pluginId">
					<th scope="row" data-ui-selection="text">
						{{ row.pluginId }}
					</th>
					<td>
						<UiBadge tone="warning">{{ t('marketplace.dependency.state.' + row.reason) }}</UiBadge>
					</td>
					<td>
						<UiButton
							appearance="soft"
							tone="primary"
							density="compact"
							@click="$emit('recover', row.pluginId)"
						>
							{{ t('marketplace.dependency.action.' + row.reason) }}
						</UiButton>
					</td>
				</tr>
			</tbody>
		</table>
	</UiScrollArea>
</template>

<style scoped>
	.marketplace-dependency-table {
		max-block-size: min(196px, 30dvh);
		min-inline-size: 0;
		border: 1px solid var(--ui-border);
		border-radius: 12px;
		background: var(--ui-surface);
		container-type: inline-size;
	}
	.marketplace-dependency-table table {
		inline-size: 100%;
		border-collapse: separate;
		border-spacing: 0;
		table-layout: fixed;
		text-align: start;
		font-size: 13px;
	}
	.marketplace-dependency-table thead {
		position: sticky;
		inset-block-start: 0;
		z-index: 1;
		background: color-mix(in srgb, var(--ui-muted) 8%, var(--ui-surface));
		color: var(--ui-muted);
	}
	.marketplace-dependency-table :is(th, td) {
		padding: 8px 12px;
		text-align: start;
	}
	.marketplace-dependency-table :is(th, td):nth-child(n + 2) {
		text-align: center;
	}
	.marketplace-dependency-table tbody tr + tr > * {
		border-block-start: 1px solid var(--ui-border);
	}
	.marketplace-dependency-table th[scope='row'] {
		overflow-wrap: anywhere;
	}
	.dependency-state {
		inline-size: 92px;
	}
	.dependency-action {
		inline-size: 124px;
	}
	@container (max-width: 340px) {
		.marketplace-dependency-table :is(th, td) {
			padding-inline: 6px;
		}
		.dependency-state {
			inline-size: 70px;
		}
		.dependency-action {
			inline-size: 104px;
		}
		.marketplace-dependency-table [data-ui='button'] {
			--ui-button-padding-inline: 6px;
		}
	}
	@media (any-pointer: coarse) {
		.marketplace-dependency-table td {
			padding-block: 4px;
		}
		.marketplace-dependency-table td [data-ui='button'] {
			--ui-button-height: 44px;
		}
	}
</style>
