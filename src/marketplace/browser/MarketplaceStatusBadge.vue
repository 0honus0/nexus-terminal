<script setup lang="ts">
	import { LoaderCircle } from '@lucide/vue';
	import { computed } from 'vue';
	import { useI18n } from 'vue-i18n';
	import { UiBadge } from '../../ui/browser/ui-components-api.js';
	import { marketplaceStatusTones, type MarketplaceInstalledStatus } from './marketplace-presentation.js';

	const props = defineProps<{ status: MarketplaceInstalledStatus; plain?: boolean }>();
	const { locale, t, te } = useI18n({ useScope: 'global' });
	const busy = computed(() => props.status === 'starting' || props.status === 'stopping');
	const label = computed(() => t('marketplace.status.' + props.status));
	const text = computed(() => {
		const key = 'marketplace.statusCompact.' + props.status;
		return props.plain && te(key, locale.value) ? t(key) : label.value;
	});
</script>

<template>
	<UiBadge
		:class="{ 'marketplace-status-plain': plain }"
		:tone="marketplaceStatusTones[status]"
		:dot="!busy && !plain"
		role="status"
		:title="label"
		:aria-label="busy || plain ? label : undefined"
	>
		<LoaderCircle v-if="busy" class="marketplace-status-spinner" aria-hidden="true" />
		<span v-else class="marketplace-status-label">{{ text }}</span>
	</UiBadge>
</template>

<style scoped>
	.marketplace-status-label {
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
	}
	.marketplace-status-plain {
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
		block-size: 1.5em;
	}
	@media (prefers-reduced-motion: no-preference) {
		html:not([data-ui-motion='reduced']) .marketplace-status-spinner {
			animation: marketplace-status-spin 1s linear infinite;
		}
	}
	@keyframes marketplace-status-spin {
		to {
			transform: rotate(360deg);
		}
	}
</style>
