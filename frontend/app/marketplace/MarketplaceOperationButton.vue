<script setup lang="ts">
	import { toRef } from 'vue';
	import { UiButton } from '../../ui/components/ui-components-api.js';
	import { useMarketplaceLoading } from './use-marketplace-loading.js';

	const props = defineProps<{ pending?: boolean }>();
	const showLoading = useMarketplaceLoading(toRef(() => !!props.pending));
</script>

<template>
	<UiButton
		class="marketplace-operation-button"
		:loading="showLoading"
		:aria-disabled="pending || undefined"
		:aria-busy="pending || undefined"
		loading-focusable
		loading-animation="spinner"
	>
		<template #leading><span class="operation-spinner-space" aria-hidden="true" /></template>
		<slot />
	</UiButton>
</template>

<style scoped>
	.marketplace-operation-button :deep([data-ui-part='button-content']) {
		position: relative;
	}
	.marketplace-operation-button :deep([data-ui-part='button-leading']) {
		position: absolute;
		inset-inline-start: auto;
		inset-inline-end: calc(100% + 7px);
	}
	.operation-spinner-space {
		inline-size: 1em;
		block-size: 1em;
	}
</style>
