<script setup lang="ts">
	import type { UiSwitchProps } from './ui-component-types.js';
	import { SwitchRoot, SwitchThumb } from 'reka-ui';
	import { useTemplateRef, watch } from 'vue';
	import { useUiMotion } from '../motion/ui-motion-api.js';
	defineProps<UiSwitchProps>();
	const model = defineModel<boolean>({ default: false });
	const thumb = useTemplateRef<InstanceType<typeof SwitchThumb>>('thumb');
	const { play } = useUiMotion();

	watch(
		model,
		(checked) => {
			const element = thumb.value?.$el as HTMLElement | undefined;
			if (!element) return;
			const off = { transform: 'none', backgroundColor: 'var(--ui-muted)' };
			const on = {
				transform: 'translateX(var(--_ui-switch-travel))',
				backgroundColor: 'var(--ui-primary-text)',
			};
			play(element, checked ? [off, on] : [on, off], 140);
		},
		{ flush: 'post' },
	);
</script>
<template>
	<SwitchRoot
		v-model="model"
		class="ui-switch"
		data-ui="switch"
		:disabled="disabled"
		:name="name"
		:required="required"
		><SwitchThumb ref="thumb" class="ui-switch__thumb"
	/></SwitchRoot>
</template>
<style scoped>
	.ui-switch {
		--_ui-switch-travel: 18px;
		display: flex;
		align-items: center;
		flex-shrink: 0;
		width: 44px;
		height: 26px;
		padding: 3px;
		border: 1px solid var(--ui-border);
		border-radius: 999px;
		background: var(--ui-background);
		cursor: pointer;
	}
	.ui-switch[data-state='checked'] {
		background: var(--ui-primary);
		border-color: var(--ui-primary);
	}
	.ui-switch__thumb {
		width: 18px;
		height: 18px;
		border-radius: 50%;
		background: var(--ui-muted);
	}
	.ui-switch[data-state='checked'] .ui-switch__thumb {
		transform: translateX(var(--_ui-switch-travel));
		background: var(--ui-primary-text);
	}
	.ui-switch:focus-visible {
		outline: 2px solid var(--ui-primary);
		outline-offset: 3px;
	}
	.ui-switch[data-disabled] {
		opacity: 0.5;
		cursor: default;
	}
</style>
