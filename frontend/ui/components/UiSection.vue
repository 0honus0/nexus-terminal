<script setup lang="ts">
	import type { UiSectionProps } from './ui-component-types.js';
	import { useId, useTemplateRef, watch } from 'vue';
	import { CollapsibleRoot, CollapsibleTrigger, CollapsibleContent } from 'reka-ui';
	import { ChevronDown } from '@lucide/vue';
	import { useUiMotion } from '../motion/ui-motion-api.js';
	withDefaults(defineProps<UiSectionProps>(), { appearance: 'plain', collapsible: false });
	const open = defineModel<boolean>('open', { default: true });
	// 标题先于正文渲染，预先分配 ID，保证首次展开时按钮已关联到正文。
	const contentId = useId();
	const badgeId = useId();
	const content = useTemplateRef<HTMLElement>('content');
	const { fadeIn } = useUiMotion();

	watch(
		open,
		(expanded) => {
			if (expanded && content.value) fadeIn(content.value);
		},
		{ flush: 'post' },
	);
</script>

<template>
	<CollapsibleRoot
		as="section"
		class="ui-section"
		data-ui="section"
		:data-appearance="appearance"
		:open="!collapsible || open"
		@update:open="open = $event"
	>
		<header
			v-if="title || description || $slots.badge || $slots.actions || collapsible"
			class="ui-section__header"
			data-ui-part="section-header"
		>
			<component v-if="collapsible" :is="title ? 'h2' : 'div'" class="ui-section__disclosure">
				<CollapsibleTrigger
					class="ui-section__trigger"
					data-ui-part="section-trigger"
					:aria-label="title"
					:aria-controls="contentId"
					:aria-describedby="$slots.badge ? badgeId : undefined"
				>
					<span class="ui-section__heading" data-ui-part="section-heading">
						<span v-if="title" class="ui-section__title">
							<component :is="icon" v-if="icon" :size="18" aria-hidden="true" />{{ title }}
						</span>
						<span v-if="description" class="ui-section__description">{{ description }}</span>
					</span>
					<span v-if="$slots.badge" :id="badgeId" class="ui-section__badge"><slot name="badge" /></span>
					<ChevronDown class="ui-section__chevron" :size="16" aria-hidden="true" />
				</CollapsibleTrigger>
			</component>
			<div v-else class="ui-section__heading" data-ui-part="section-heading">
				<h2 v-if="title" class="ui-section__title">
					<component :is="icon" v-if="icon" :size="18" aria-hidden="true" />{{ title }}
				</h2>
				<p v-if="description" class="ui-section__description">{{ description }}</p>
			</div>
			<div v-if="$slots.actions || (!collapsible && $slots.badge)" class="ui-section__actions">
				<slot v-if="!collapsible" name="badge" />
				<slot name="actions" />
			</div>
		</header>
		<!-- 保持表单与列表挂载；折叠仅隐藏内容，不重置输入或业务状态。 -->
		<CollapsibleContent v-if="collapsible" as-child force-mount>
			<div v-show="open" :id="contentId" ref="content" class="ui-section__content"><slot /></div>
		</CollapsibleContent>
		<slot v-else />
	</CollapsibleRoot>
</template>

<style scoped>
	.ui-section {
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: var(--ui-layout-gap, 16px);
	}
	.ui-section[data-appearance='panel'] {
		padding: var(--ui-section-padding, 22px);
		border: 1px solid var(--ui-section-border, var(--ui-border));
		border-radius: var(--ui-section-radius, 20px);
		background: var(--ui-section-background, var(--ui-surface));
		box-shadow:
			0 1px 2px color-mix(in srgb, var(--ui-text) 5%, transparent),
			inset 0 1px color-mix(in srgb, white 17%, transparent);
	}
	.ui-section__header {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: var(--ui-layout-gap, 16px);
	}
	.ui-section__heading {
		min-width: 0;
	}
	.ui-section__disclosure {
		flex: 1;
		min-width: 0;
		margin: 0;
	}
	.ui-section__trigger {
		display: flex;
		align-items: center;
		gap: 8px;
		inline-size: 100%;
		min-block-size: 28px;
		padding: 0;
		border: 0;
		border-radius: var(--ui-control-radius, 9px);
		background: transparent;
		text-align: start;
		cursor: pointer;
	}
	.ui-section__trigger:hover {
		background: color-mix(in srgb, var(--ui-text) 5%, transparent);
	}
	.ui-section__trigger:focus-visible {
		outline: 2px solid var(--ui-primary);
		outline-offset: -2px;
	}
	.ui-section__trigger .ui-section__heading {
		flex: 1;
	}
	.ui-section__title {
		display: flex;
		align-items: center;
		gap: 10px;
		margin: 0;
		font-size: var(--ui-section-title-size, 15px);
		font-weight: 600;
		color: var(--ui-text);
		overflow-wrap: anywhere;
	}
	.ui-section__title > svg {
		flex: none;
		color: var(--ui-section-icon-color, currentColor);
	}
	.ui-section__description {
		display: block;
		margin: 8px 0 0;
		font-size: 12px;
		line-height: 1.7;
		color: var(--ui-muted);
		overflow-wrap: anywhere;
	}
	.ui-section__actions {
		display: flex;
		align-items: center;
		gap: 8px;
		flex: none;
	}
	.ui-section__badge {
		display: flex;
		flex: none;
	}
	.ui-section__content {
		display: flex;
		flex-direction: column;
		gap: var(--ui-layout-gap, 16px);
		min-width: 0;
	}
	.ui-section__chevron {
		margin-inline: 6px;
		flex: none;
		color: var(--ui-muted);
		transition: transform var(--ui-motion-duration, 140ms);
	}
	.ui-section__trigger[aria-expanded='true'] .ui-section__chevron {
		transform: rotate(180deg);
	}
	@media (prefers-reduced-motion: reduce) {
		.ui-section__chevron {
			transition: none;
		}
	}
</style>
