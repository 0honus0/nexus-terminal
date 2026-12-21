<script setup lang="ts">
	import { LoaderCircle } from '@lucide/vue';
	import { computed } from 'vue';
	import { useI18n } from 'vue-i18n';
	import { UiBadge } from '../../ui/components/ui-components-api.js';
	import { PluginStatus } from '../../plugin/services/plugin-state-types.js';
	import { marketplaceStatusTones } from './marketplace-presentation.js';

	const props = defineProps<{ status: PluginStatus; plain?: boolean }>();
	const { t } = useI18n({ useScope: 'global' });
	const busy = computed(() => props.status === PluginStatus.Starting || props.status === PluginStatus.Stopping);
	const label = computed(() => t('marketplace.status.' + props.status));
</script>

<template>
	<UiBadge
		class="marketplace-status-badge"
		:class="{ 'marketplace-status-plain': plain }"
		:tone="marketplaceStatusTones[status]"
		:dot="!busy && !plain"
		role="status"
		:title="label"
		:aria-label="busy || plain ? label : undefined"
	>
		<LoaderCircle v-if="busy" class="marketplace-status-spinner" aria-hidden="true" />
		<span v-else class="marketplace-status-label">{{ label }}</span>
	</UiBadge>
</template>

<style scoped>
	.marketplace-status-badge {
		min-block-size: 22px;
	}
	.marketplace-status-label {
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
	}
	.marketplace-status-plain {
		min-block-size: 0;
		padding: 0;
		background: none;
		color: inherit;
		line-height: 1.2;
		text-align: center;
		white-space: normal;
		overflow-wrap: anywhere;
	}
	.marketplace-status-spinner {
		inline-size: 14px;
		block-size: 14px;
		flex: none;
		transform-origin: center;
		will-change: transform;
	}
	@media (prefers-reduced-motion: no-preference) {
		html:not([data-ui-motion='reduced']) .marketplace-status-spinner {
			animation: marketplace-status-spin calc(1s * var(--ui-motion-scale, 1)) linear infinite;
		}
	}
	@keyframes marketplace-status-spin {
		to {
			transform: rotate(360deg);
		}
	}
</style>
