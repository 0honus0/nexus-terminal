<script setup lang="ts">
	import { CircleAlert } from '@lucide/vue';
	import { computed } from 'vue';
	import { useI18n } from 'vue-i18n';
	import { UiBadge, UiScrollArea, UiTransition } from '../../ui/components/ui-components-api.js';
	import { useMarketplaceLoading } from './use-marketplace-loading.js';

	const {
		dependents,
		pending = false,
		error,
		resolvingInstall = false,
		immediate = false,
	} = defineProps<{
		dependents?: readonly string[];
		pending?: boolean;
		error?: string;
		resolvingInstall?: boolean;
		immediate?: boolean;
	}>();
	const { t, n } = useI18n({ useScope: 'global' });
	const showLoading = useMarketplaceLoading(computed(() => pending && !immediate));
	const title = computed(() => t(resolvingInstall ? 'marketplace.installFlow.resolve' : 'marketplace.affected'));
</script>

<template>
	<section
		class="marketplace-operation-impact"
		:aria-label="title"
		:data-empty="(!pending && !error && dependents?.length === 0) || undefined"
	>
		<header class="impact-header">
			<h3>{{ title }}</h3>
			<div class="impact-indicators">
				<span v-if="error && !pending" class="impact-error" role="img" :aria-label="error" :title="error">
					<CircleAlert :size="16" aria-hidden="true" />
				</span>
				<UiBadge v-if="dependents && !pending" class="impact-count">{{ n(dependents.length) }}</UiBadge>
			</div>
		</header>
		<div class="impact-viewport" :aria-busy="pending || undefined">
			<UiTransition preset="fade" :appear="false">
				<div
					v-if="pending && (showLoading || immediate)"
					key="loading"
					class="impact-panel impact-placeholder"
					aria-hidden="true"
				>
					<span v-for="index in 4" :key="index"><i /></span>
				</div>
				<UiScrollArea
					v-else-if="!pending"
					key="result"
					class="impact-panel"
					:tabindex="dependents?.length ? 0 : undefined"
					:aria-label="dependents?.length ? title : undefined"
				>
					<ul v-if="dependents?.length" class="marketplace-operation-dependents" role="list">
						<li v-for="id in dependents" :key="id" data-ui-selection="text">
							<span class="impact-plugin-package" :title="id">{{ id }}</span>
						</li>
					</ul>
					<p v-else-if="!error" class="impact-status">{{ t('marketplace.noDependents') }}</p>
				</UiScrollArea>
			</UiTransition>
		</div>
		<span class="impact-announcement" aria-live="polite">{{
			pending ? t(resolvingInstall ? 'marketplace.installFlow.resolving' : 'marketplace.loadingImpact') : ''
		}}</span>
	</section>
</template>

<style scoped>
	.marketplace-operation-impact {
		position: relative;
		display: grid;
		grid-template-rows: auto minmax(0, 1fr);
		min-inline-size: 0;
		container-type: inline-size;
		overflow: hidden;
		border: 1px solid var(--ui-border);
		border-radius: 12px;
		background: light-dark(
			color-mix(in srgb, #ffffff 74%, var(--ui-surface)),
			color-mix(in srgb, var(--ui-text) 3%, var(--ui-surface))
		);
	}
	.impact-header {
		display: flex;
		block-size: 40px;
		align-items: center;
		justify-content: space-between;
		gap: 8px;
		padding: 0 12px;
		border-block-end: 1px solid var(--ui-border);
	}
	.impact-header h3 {
		margin: 0;
		font-size: 14px;
		font-weight: 650;
	}
	.impact-count {
		min-inline-size: 24px;
		justify-content: center;
		font-family: var(--ui-font-numeral);
		font-weight: 700;
		font-variant-numeric: tabular-nums;
	}
	.impact-indicators {
		display: flex;
		align-items: center;
		gap: 8px;
	}
	.impact-error {
		display: flex;
		color: var(--ui-danger);
	}
	.impact-viewport {
		display: grid;
		grid-template-rows: minmax(0, 1fr);
		block-size: var(--marketplace-impact-content-height, 170px);
	}
	.impact-panel {
		grid-area: 1 / 1;
		min-inline-size: 0;
		min-block-size: 0;
		padding: 4px 12px;
	}
	@container (max-width: 260px) {
		.impact-header,
		.impact-panel {
			padding-inline: 8px;
		}
		.impact-plugin-package {
			letter-spacing: -0.02em;
		}
	}
	.impact-placeholder > span,
	.marketplace-operation-dependents > li {
		display: flex;
		min-block-size: 40px;
		align-items: center;
		padding-block: 7px;
	}
	.impact-placeholder > span + span,
	.marketplace-operation-dependents > li + li {
		border-block-start: 1px solid var(--ui-border);
	}
	.impact-placeholder i {
		inline-size: min(64%, 210px);
		block-size: 8px;
		border-radius: 999px;
		background: color-mix(in srgb, var(--ui-text) 9%, var(--ui-surface));
	}
	.impact-placeholder > span:nth-child(2) i {
		inline-size: min(78%, 250px);
	}
	.impact-placeholder > span:nth-child(3) i {
		inline-size: min(52%, 175px);
	}
	.impact-placeholder > span:nth-child(4) i {
		inline-size: min(70%, 225px);
	}
	@media (prefers-reduced-motion: no-preference) {
		html:not([data-ui-motion='reduced']) .impact-placeholder i {
			animation: impact-skeleton-pulse calc(1.5s * var(--ui-motion-scale, 1)) ease-in-out infinite;
		}
		html:not([data-ui-motion='reduced']) .impact-placeholder > span:nth-child(2) i {
			animation-delay: var(--ui-motion-duration, 140ms);
		}
		html:not([data-ui-motion='reduced']) .impact-placeholder > span:nth-child(3) i {
			animation-delay: calc(280ms * var(--ui-motion-scale, 1));
		}
		html:not([data-ui-motion='reduced']) .impact-placeholder > span:nth-child(4) i {
			animation-delay: calc(420ms * var(--ui-motion-scale, 1));
		}
	}
	@keyframes impact-skeleton-pulse {
		0%,
		100% {
			opacity: 0.48;
		}
		50% {
			opacity: 0.92;
		}
	}
	.marketplace-operation-dependents {
		margin: 0;
		padding: 0;
		list-style: none;
	}
	.impact-plugin-package {
		flex: 1;
		min-inline-size: 0;
		overflow: hidden;
		font-size: 13px;
		font-weight: 550;
		line-height: 1.4;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.impact-status {
		display: flex;
		min-block-size: 42px;
		align-items: center;
		gap: 8px;
		margin: 4px 0;
		padding: 8px 10px;
		border-radius: 8px;
		background: var(--ui-surface);
		color: var(--ui-muted);
		font-size: 13px;
		line-height: 1.4;
	}
	.impact-announcement {
		position: absolute;
		inline-size: 1px;
		block-size: 1px;
		overflow: hidden;
		clip-path: inset(50%);
		white-space: nowrap;
	}
</style>
