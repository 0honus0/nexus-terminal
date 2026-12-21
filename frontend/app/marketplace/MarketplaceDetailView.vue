<script setup lang="ts">
	import { onMounted, useTemplateRef } from 'vue';
	import { useUiMotion } from '../../ui/motion/ui-motion-api.js';

	const view = useTemplateRef<HTMLElement>('view');
	const { play } = useUiMotion();

	onMounted(() => {
		play(
			view.value!,
			[
				{ opacity: 0, transform: 'translate3d(10px, 0, 0)' },
				{ opacity: 1, transform: 'translate3d(0, 0, 0)' },
			],
			210,
		);
	});
</script>

<template>
	<div ref="view" class="marketplace-detail-view" role="region"><slot /></div>
</template>

<style scoped>
	.marketplace-detail-view {
		width: 100%;
		padding: 14px 0 38px;
	}
	@container (max-width: 660px) {
		.marketplace-detail-view {
			padding: 10px 0 28px;
		}
	}
</style>
