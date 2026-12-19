<script setup lang="ts">
	import type { UiEmptyStateProps } from '../ui-component-types.js';
	defineProps<UiEmptyStateProps>();
</script>
<template>
	<div class="ui-empty-state" data-ui="empty-state" :data-raised="raised || undefined">
		<span v-if="icon || $slots.icon" class="ui-empty-state__icon" data-ui-part="empty-state-icon" aria-hidden="true"
			><slot name="icon"><component data-ui-part="empty-state-glyph" :is="icon" :size="26" /></slot
		></span>
		<h3 data-ui-part="empty-state-title">{{ title }}</h3>
		<p v-if="description">{{ description }}</p>
		<div v-if="$slots.default" class="ui-empty-state__actions"><slot /></div>
	</div>
</template>
<style scoped>
	.ui-empty-state {
		display: flex;
		flex-direction: column;
		align-items: center;
		justify-content: center;
		gap: 12px;
		padding: 40px min(20px, 4%);
		text-align: center;
		color: var(--ui-text);
	}
	.ui-empty-state[data-raised] {
		padding-block: 24px 56px;
	}
	.ui-empty-state__icon {
		display: grid;
		place-items: center;
		width: 56px;
		height: 56px;
		border-radius: 18px;
		color: var(--ui-muted);
		background: color-mix(in srgb, var(--ui-muted) 8%, transparent);
	}
	h3,
	p,
	.ui-empty-state__actions {
		max-inline-size: 100%;
		overflow-wrap: anywhere;
	}
	h3,
	p {
		margin: 0;
		text-wrap: balance;
	}
	h3 {
		font-size: 14px;
		font-weight: 600;
	}
	p {
		color: var(--ui-muted);
		font-size: 12px;
		line-height: 1.8;
	}
	.ui-empty-state__actions {
		display: flex;
		flex-wrap: wrap;
		justify-content: center;
		gap: 8px;
		margin-top: 4px;
	}
</style>
