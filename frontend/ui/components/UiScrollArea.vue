<script setup lang="ts">
	import { Primitive, ScrollAreaRoot, ScrollAreaScrollbar, ScrollAreaThumb, ScrollAreaViewport } from 'reka-ui';
	import { useAttrs, useTemplateRef } from 'vue';
	import type { UiScrollAreaProps } from '../ui-component-types.js';

	// 保持单一模板根，让调用方的 scoped 尺寸规则作用到浮动外框或原有 as-child 节点。
	defineOptions({ inheritAttrs: false });
	const props = withDefaults(defineProps<UiScrollAreaProps>(), {
		asChild: false,
		gutter: 'auto',
		overflow: 'auto',
		scrollbar: 'auto',
	});
	const attrs = useAttrs();
	const frame = useTemplateRef<InstanceType<typeof ScrollAreaRoot>>('frame');
	const axes = ['vertical', 'horizontal'] as const;

	// 布局和定位留在外框。语义、焦点与滚动事件必须属于实际滚动的同一个元素。
	function attributes(viewport: boolean) {
		return Object.fromEntries(
			Object.entries(attrs).filter(
				([key]) =>
					viewport ===
					(key === 'role' ||
						key === 'tabindex' ||
						key.startsWith('aria-') ||
						/^on(Scroll|Focus|Blur|Key|Wheel)/.test(key)),
			),
		);
	}

	defineExpose({
		focus: () => frame.value?.viewport?.focus(),

		scrollTop: () => frame.value?.scrollTop(),
	});
</script>

<template>
	<Primitive
		v-if="props.asChild || props.overflow === 'hidden' || props.scrollbar === 'hidden'"
		v-bind="$attrs"
		:as-child="props.asChild"
		class="ui-scroll-area"
		:data-scrollbar-gutter="props.gutter"
		:data-scroll-overflow="props.overflow"
		:data-scrollbar="props.scrollbar"
		><slot
	/></Primitive>
	<ScrollAreaRoot
		v-else
		ref="frame"
		:style="{ position: undefined }"
		v-bind="attributes(false)"
		class="ui-scroll-area ui-scroll-frame"
		type="scroll"
		:scroll-hide-delay="650"
		:data-scrollbar-gutter="props.gutter"
		:data-scroll-overflow="props.overflow"
		:data-scrollbar="props.scrollbar"
	>
		<ScrollAreaViewport v-bind="attributes(true)" class="ui-scroll-viewport" data-ui-scroll-viewport as-child>
			<div class="ui-scroll-content" data-ui-scroll-content><slot /></div>
		</ScrollAreaViewport>
		<ScrollAreaScrollbar
			v-for="axis in axes"
			:key="axis"
			class="ui-scrollbar"
			:orientation="axis"
			aria-hidden="true"
		>
			<ScrollAreaThumb class="ui-scroll-thumb" />
		</ScrollAreaScrollbar>
	</ScrollAreaRoot>
</template>
