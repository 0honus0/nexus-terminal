<script setup lang="ts">
	import { Puzzle } from '@lucide/vue';
	import { computed } from 'vue';
	import { useI18n } from 'vue-i18n';
	import { UiButton, UiEmptyState } from '../../ui/components/ui-components-api.js';
	import type { PluginInventoryApi } from '../../plugin/registry/plugin-inventory-api.js';
	import { installedPluginName } from '../../plugin/registry/plugin-label-api.js';

	const { inventory, pluginId } = defineProps<{ inventory: PluginInventoryApi; pluginId: string }>();
	const emit = defineEmits<{ recover: [pluginId: string] }>();
	const { t, locale } = useI18n({ useScope: 'global' });
	const block = computed(() => inventory.primaryBlock(pluginId));
	const title = computed(() => {
		const cause = block.value;
		if (!cause) return t('marketplace.status.blocked');
		const dependency = inventory.byId.value?.get(cause.pluginId);
		const name = dependency ? installedPluginName(dependency, locale.value) : cause.pluginId;
		return t('marketplace.dependency.' + cause.reason, { name });
	});
</script>

<template>
	<UiEmptyState class="dependency-blocked-window" :icon="Puzzle" :title="title">
		<UiButton v-if="block" appearance="soft" tone="primary" @click="emit('recover', pluginId)">
			{{ t('marketplace.dependency.action.' + block.reason) }}
		</UiButton>
	</UiEmptyState>
</template>

<style scoped>
	.dependency-blocked-window {
		min-block-size: 100%;
		overflow-wrap: anywhere;
	}
</style>
