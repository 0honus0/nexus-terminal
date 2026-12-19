<script setup lang="ts">
	import { CircleAlert } from '@lucide/vue';

	defineProps<{
		notice: string;
		hint?: string;
		tone?: 'warning' | 'danger';
	}>();
</script>

<template>
	<div class="marketplace-action-notice" :data-tone="tone ?? 'warning'">
		<CircleAlert :size="16" aria-hidden="true" />
		<div>
			<p>
				{{ notice }}<span v-if="hint">{{ ' ' }}{{ hint }}</span>
			</p>
			<slot />
		</div>
	</div>
</template>

<style scoped>
	.marketplace-action-notice {
		--_notice-tone: var(--ui-warning);
		display: grid;
		grid-template-columns: auto minmax(0, 1fr);
		align-items: start;
		gap: 10px;
		padding: 11px 14px;
		border: 1px solid color-mix(in srgb, var(--_notice-tone) 26%, var(--ui-border));
		border-radius: 13px;
		background: color-mix(in srgb, var(--_notice-tone) 6%, light-dark(#ffffff, var(--ui-surface)));
		box-shadow: inset 0 1px 0 light-dark(rgba(255, 255, 255, 0.78), rgba(255, 255, 255, 0.05));
	}

	.marketplace-action-notice[data-tone='danger'] {
		--_notice-tone: var(--ui-danger);
	}

	.marketplace-action-notice svg {
		margin-top: 2px;
		color: var(--_notice-tone);
	}

	.marketplace-action-notice p {
		margin: 0;
		color: var(--ui-text);
		font-size: 13px;
		font-weight: 560;
		line-height: 1.45;
		overflow-wrap: anywhere;
	}
	.marketplace-action-notice p span {
		display: inline-block;
	}
</style>
