<script setup lang="ts">
	import { AppWindow, Package, Puzzle } from '@lucide/vue';
	import { computed, useTemplateRef, type Component } from 'vue';
	import { useI18n } from 'vue-i18n';
	import { UiButton } from '../../ui/ui-components-api.js';
	import type { MarketplaceDependencyBlock, MarketplacePlugin } from './marketplace-types.js';
	import MarketplaceStatusBadge from './MarketplaceStatusBadge.vue';
	import { marketplaceStatusTones, type MarketplaceInstalledStatus } from './marketplace-presentation.js';

	const props = defineProps<{
		name: string;
		pluginId?: string;
		description?: string;
		kind: MarketplacePlugin['kind'];
		status: MarketplaceInstalledStatus;
		icon?: Component;
		color?: string;
		version: string;
		builtin?: boolean;
		openable?: boolean;
		recovery?: { kind: MarketplaceDependencyBlock['reason'] | 'multiple'; pending: boolean };
		updateVersion?: string;
		updateDisabled?: boolean;
		actionBusy?: boolean;
	}>();
	const emit = defineEmits<{
		manage: [];
		open: [];
		enable: [];
		recover: [];
		update: [trigger: HTMLButtonElement];
	}>();
	const hit = useTemplateRef<HTMLButtonElement>('hit');
	defineExpose({
		get pluginId() {
			return props.pluginId;
		},

		focusManage: () => {
			hit.value?.focus({ preventScroll: true });
			return !!hit.value;
		},
	});
	const { t } = useI18n({ useScope: 'global' });
	const icon = computed(
		() => props.icon ?? (props.kind === 'application' ? AppWindow : props.kind === 'extension' ? Puzzle : Package),
	);
	const rowStyle = computed(() => (props.color ? { '--_plugin-accent': props.color } : undefined));

	const inlineBadge = computed(() => {
		if (props.updateVersion) return { label: `↑ v${props.updateVersion}`, tone: 'primary' as const };
		if (props.recovery) return { label: t('marketplace.status.blocked'), tone: 'warning' as const };
		if (props.status === 'configuration')
			return { label: t('marketplace.status.configuration'), tone: 'warning' as const };
		if (props.status === 'disabled') return { label: t('marketplace.status.disabled'), tone: 'muted' as const };
		return undefined;
	});

	const showRuntimeStatus = computed(
		() =>
			!inlineBadge.value &&
			props.status !== 'available' &&
			props.status !== 'disabled' &&
			marketplaceStatusTones[props.status] !== 'warning',
	);

	type QuickAction = {
		kind: 'update' | 'recover' | 'open' | 'enable' | 'manage';
		label: string;
		ariaLabel: string;
		variant: 'primary' | 'warning' | 'ghost';
		loading?: boolean;
		disabled?: boolean;
	};

	const quickAction = computed<QuickAction>(() => {
		if (props.updateVersion)
			return {
				kind: 'update',
				label: t('marketplace.confirmUpdate'),
				ariaLabel: t('marketplace.updateNamed', { name: props.name, version: props.updateVersion }),
				variant: 'primary',
				disabled: props.updateDisabled,
			};
		if (props.recovery)
			return {
				kind: 'recover',
				label: t('marketplace.dependency.card.' + props.recovery.kind),
				ariaLabel: t('marketplace.dependency.cardNamed.' + props.recovery.kind, { name: props.name }),
				variant: 'warning',
				loading: props.recovery.pending,
			};
		if (props.status === 'configuration' && props.openable)
			return {
				kind: 'open',
				label: t('marketplace.configureApplication'),
				ariaLabel: t('marketplace.configureNamedApplication', { name: props.name }),
				variant: 'warning',
			};
		if (props.status === 'disabled')
			return {
				kind: 'enable',
				label: t('marketplace.enable'),
				ariaLabel: t('marketplace.enablePlugin'),
				variant: 'ghost',
				loading: props.actionBusy,
			};
		if (props.openable)
			return {
				kind: 'open',
				label: t('marketplace.open'),
				ariaLabel: t('marketplace.openNamedApplication', { name: props.name }),
				variant: props.builtin ? 'ghost' : 'primary',
			};
		return {
			kind: 'manage',
			label: t('marketplace.manage'),
			ariaLabel: t('marketplace.manageBuiltin', { name: props.name }),
			variant: 'ghost',
		};
	});

	function runQuickAction(event: MouseEvent): void {
		event.stopPropagation();
		const action = quickAction.value.kind;
		if (action === 'update') emit('update', event.currentTarget as HTMLButtonElement);
		else if (action === 'recover') emit('recover');
		else if (action === 'open') emit('open');
		else if (action === 'enable') emit('enable');
		else emit('manage');
	}
</script>

<template>
	<li class="installed-card-item" :data-marketplace-plugin="pluginId">
		<div class="installed-card" :style="rowStyle" :data-tone="marketplaceStatusTones[status]" :data-status="status">
			<button
				ref="hit"
				type="button"
				class="installed-card__hit"
				:aria-label="t('marketplace.manageBuiltin', { name })"
				@click="emit('manage')"
			/>
			<span class="installed-card__art" aria-hidden="true">
				<component :is="icon" :size="22" :stroke-width="1.85" />
			</span>
			<div class="installed-card__main" data-ui-selection="text">
				<div class="installed-card__header">
					<h3 class="installed-card__name" :title="name">{{ name }}</h3>
					<span
						v-if="inlineBadge"
						class="installed-card__badge"
						:data-badge-tone="inlineBadge.tone"
						:title="updateVersion ? t('marketplace.updateVersion', { version: updateVersion }) : undefined"
					>
						{{ inlineBadge.label }}
					</span>
					<MarketplaceStatusBadge
						v-else-if="showRuntimeStatus"
						class="installed-card__status"
						:status="status"
						plain
					/>
				</div>
				<p v-if="description" class="installed-card__description" :title="description">
					{{ description }}
				</p>
			</div>
			<UiButton
				class="installed-card__action"
				:class="`is-${quickAction.variant}`"
				appearance="soft"
				density="compact"
				:disabled="quickAction.disabled"
				:loading="quickAction.loading"
				loading-focusable
				:aria-label="quickAction.ariaLabel"
				@click="runQuickAction"
			>
				{{ quickAction.label }}
			</UiButton>
		</div>
	</li>
</template>

<style scoped>
	.installed-card-item {
		display: block;
		min-width: 0;
	}
	.installed-card {
		--_card-accent: var(--_plugin-accent, var(--ui-primary));
		position: relative;
		display: grid;
		grid-template-columns: auto minmax(0, 1fr) auto;
		align-items: center;
		gap: 15px;
		min-inline-size: 0;
		padding: 13px 12px;
		margin: 0 -12px;
		border: 0;
		border-radius: 16px;
		background: transparent;
		color: var(--ui-text);
		transition: background-color 140ms ease;
	}
	.installed-card::after {
		position: absolute;
		inset-inline-start: 73px;
		inset-inline-end: 12px;
		inset-block-end: 0;
		block-size: 1px;
		background: color-mix(in srgb, var(--ui-border) 50%, transparent);
		content: '';
		pointer-events: none;
		transition: opacity 140ms ease;
	}
	.installed-card-item:last-child .installed-card::after,
	.installed-card:hover::after,
	.installed-card:has(.installed-card__hit:focus-visible)::after {
		opacity: 0;
	}
	.installed-card:hover {
		background: light-dark(
			color-mix(in srgb, #ffffff 74%, transparent),
			color-mix(in srgb, var(--ui-text) 5%, transparent)
		);
	}
	.installed-card:has(.installed-card__hit:focus-visible) {
		outline: 2px solid color-mix(in srgb, var(--ui-primary) 55%, transparent);
		outline-offset: -2px;
	}
	.installed-card__hit {
		position: absolute;
		inset: 0;
		z-index: 0;
		border: 0;
		border-radius: inherit;
		background: transparent;
		cursor: pointer;
	}
	.installed-card__hit:focus-visible {
		outline: none;
	}
	.installed-card[data-status='disabled'] {
		--_card-accent: light-dark(#767a84, #9ca0ab);
	}
	/* 标志性柔光釉面应用图标 */
	.installed-card__art {
		position: relative;
		z-index: 1;
		pointer-events: none;
		display: grid;
		place-items: center;
		inline-size: 46px;
		block-size: 46px;
		flex: none;
		border-radius: 14px;
		background:
			radial-gradient(ellipse 90% 70% at 24% 8%, rgba(255, 255, 255, 0.34), transparent 64%),
			linear-gradient(
				148deg,
				light-dark(
						color-mix(in srgb, var(--_card-accent) 82%, #ffffff),
						color-mix(in srgb, var(--_card-accent) 36%, #1d1a2c)
					)
					0%,
				light-dark(var(--_card-accent), color-mix(in srgb, var(--_card-accent) 22%, #151322)) 100%
			);
		border: 1px solid color-mix(in srgb, var(--_card-accent) 36%, transparent);
		color: light-dark(#ffffff, var(--_card-accent));
		box-shadow:
			0 7px 16px -7px light-dark(color-mix(in srgb, var(--_card-accent) 52%, transparent), rgba(0, 0, 0, 0.52)),
			inset 0 1px 0 light-dark(rgba(255, 255, 255, 0.42), rgba(255, 255, 255, 0.14));
		transition: transform 170ms cubic-bezier(0.22, 1, 0.36, 1);
	}
	.installed-card:hover .installed-card__art {
		transform: scale(1.03);
	}
	.installed-card[data-status='disabled'] .installed-card__art {
		filter: grayscale(0.75);
		opacity: 0.56;
		box-shadow: none;
	}
	.installed-card__main {
		position: relative;
		z-index: 1;
		pointer-events: none;
		display: grid;
		gap: 2px;
		min-inline-size: 0;
		padding-inline-end: 6px;
	}
	.installed-card__header {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 5px 7px;
		min-inline-size: 0;
	}
	.installed-card__name {
		min-inline-size: 0;
		margin: 0;
		font-size: 15px;
		font-weight: 650;
		line-height: 1.32;
		letter-spacing: -0.012em;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.installed-card__description {
		margin: 0;
		color: var(--ui-muted);
		font-size: 12.5px;
		font-weight: 420;
		line-height: 1.45;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.installed-card__badge {
		display: inline-flex;
		align-items: center;
		padding: 1.5px 7px;
		border-radius: 999px;
		font-size: 11px;
		font-weight: 620;
		font-variant-numeric: tabular-nums;
		line-height: 1.35;
		white-space: nowrap;
	}
	.installed-card__badge[data-badge-tone='primary'] {
		background: color-mix(in srgb, var(--ui-primary) 12%, transparent);
		color: var(--ui-primary);
	}
	.installed-card__badge[data-badge-tone='warning'] {
		background: color-mix(in srgb, var(--ui-warning) 15%, transparent);
		color: var(--ui-warning);
	}
	.installed-card__badge[data-badge-tone='muted'] {
		background: color-mix(in srgb, var(--ui-text) 7%, transparent);
		color: var(--ui-muted);
	}
	.installed-card__status {
		white-space: nowrap;
	}
	.installed-card__action {
		position: relative;
		z-index: 2;
		flex: none;
		min-inline-size: 64px;
		--ui-button-height: 30px;
		--ui-button-radius: 999px;
		--ui-button-padding-inline: 16px;
		--ui-button-font-size: 12.5px;
		--ui-button-font-weight: 650;
		--ui-button-border: transparent;
		--ui-button-hover-border: transparent;
		--ui-button-background-image: none;
		--ui-button-shadow: none;
		--ui-button-hover-shadow: none;
		--ui-button-backdrop-filter: none;
	}
	.installed-card__action.is-primary {
		--ui-button-background: color-mix(
			in srgb,
			var(--ui-primary) 13%,
			var(--ui-tile-chip-bg, rgba(255, 255, 255, 0.6))
		);
		--ui-button-text: var(--ui-primary);
		--ui-button-hover-background: var(--ui-primary);
		--ui-button-hover-text: var(--ui-primary-text);
		--ui-button-active-background: color-mix(in srgb, var(--ui-primary) 88%, #000);
		--ui-button-active-text: var(--ui-primary-text);
	}
	.installed-card__action.is-warning {
		--ui-button-background: color-mix(
			in srgb,
			var(--ui-warning) 16%,
			var(--ui-tile-chip-bg, rgba(255, 255, 255, 0.6))
		);
		--ui-button-text: var(--ui-warning);
		--ui-button-hover-background: var(--ui-warning);
		--ui-button-hover-text: #ffffff;
		--ui-button-active-background: color-mix(in srgb, var(--ui-warning) 88%, #000);
		--ui-button-active-text: #ffffff;
	}
	.installed-card__action.is-ghost {
		--ui-button-background: var(--ui-tile-chip-bg, color-mix(in srgb, var(--ui-text) 6%, var(--ui-background)));
		--ui-button-text: var(--ui-text);
		--ui-button-hover-background: color-mix(in srgb, var(--ui-primary) 15%, var(--ui-tile-chip-bg, #ffffff));
		--ui-button-hover-text: var(--ui-primary);
		--ui-button-active-background: color-mix(in srgb, var(--ui-primary) 22%, var(--ui-tile-chip-bg, #ffffff));
	}
	@container (min-width: 760px) {
		.installed-card-item {
			display: flex;
		}
		.installed-card {
			--_ink: light-dark(
				color-mix(in srgb, var(--_card-accent) 44%, #1f192d),
				color-mix(in srgb, var(--_card-accent) 16%, #f4f1fb)
			);
			--_muted: light-dark(
				color-mix(in srgb, var(--_card-accent) 30%, #554c68),
				color-mix(in srgb, var(--_card-accent) 24%, #beb6d2)
			);
			--_edge: light-dark(
				color-mix(in srgb, var(--_card-accent) 28%, transparent),
				color-mix(in srgb, var(--_card-accent) 26%, transparent)
			);
			isolation: isolate;
			overflow: hidden;
			width: 100%;
			margin: 0;
			padding: 15px 16px;
			gap: 14px;
			border-radius: calc(var(--ui-tile-radius, 22px) - 2px);
			background: linear-gradient(
				150deg,
				light-dark(
					color-mix(in srgb, var(--_card-accent) 8%, #ffffff),
					color-mix(in srgb, var(--_card-accent) 18%, #1d1a2c)
				),
				light-dark(
					color-mix(in srgb, var(--_card-accent) 16%, #ffffff),
					color-mix(in srgb, var(--_card-accent) 26%, #241f35)
				)
			);
			color: var(--_ink);
			box-shadow:
				var(
					--ui-tile-shadow,
					0 10px 26px -10px light-dark(rgba(48, 36, 84, 0.14), rgba(0, 0, 0, 0.44)),
					0 2px 6px -1px light-dark(rgba(48, 36, 84, 0.06), rgba(0, 0, 0, 0.24))
				),
				inset 0 1px 0 var(--ui-tile-rim, rgba(255, 255, 255, 0.84)),
				inset 0 0 0 1px var(--_edge);
			transition:
				box-shadow 190ms cubic-bezier(0.22, 1, 0.36, 1),
				transform 190ms cubic-bezier(0.22, 1, 0.36, 1);
		}
		.installed-card::before {
			content: '';
			position: absolute;
			inset: 0;
			z-index: 0;
			border-radius: inherit;
			background: var(
				--ui-tile-bloom,
				radial-gradient(
					ellipse 90% 68% at 12% 0%,
					light-dark(rgba(255, 255, 255, 0.66), rgba(255, 255, 255, 0.08)),
					transparent 66%
				)
			);
			pointer-events: none;
		}
		.installed-card__name {
			color: var(--_ink);
		}
		.installed-card__description {
			color: var(--_muted);
		}
		.installed-card__art {
			background: color-mix(in srgb, var(--_card-accent) 12%, var(--ui-tile-icon-bg, rgba(255, 255, 255, 0.52)));
			border: 0;
			color: var(--_ink);
			box-shadow:
				inset 0 1px 0 var(--ui-tile-rim, rgba(255, 255, 255, 0.84)),
				inset 0 0 0 1px color-mix(in srgb, var(--_edge) 90%, transparent);
		}
		.installed-card[data-status='disabled'] {
			background: linear-gradient(
				150deg,
				light-dark(
					color-mix(in srgb, #ffffff 74%, var(--ui-surface)),
					color-mix(in srgb, var(--ui-text) 3%, var(--ui-surface))
				),
				light-dark(
					color-mix(in srgb, var(--ui-text) 5%, var(--ui-surface)),
					color-mix(in srgb, var(--ui-text) 5%, var(--ui-surface))
				)
			);
			box-shadow:
				0 2px 6px light-dark(rgba(28, 22, 58, 0.03), rgba(0, 0, 0, 0.16)),
				inset 0 1px 0 var(--ui-tile-rim, rgba(255, 255, 255, 0.72)),
				inset 0 0 0 1px color-mix(in srgb, var(--ui-border) 48%, transparent);
		}
		.installed-card::after {
			display: none;
		}
		.installed-card:hover {
			box-shadow:
				var(
					--ui-tile-shadow-hover,
					0 16px 34px -10px light-dark(rgba(48, 36, 84, 0.2), rgba(0, 0, 0, 0.54)),
					0 3px 9px -2px light-dark(rgba(48, 36, 84, 0.08), rgba(0, 0, 0, 0.3))
				),
				inset 0 1px 0 var(--ui-tile-rim, rgba(255, 255, 255, 0.92)),
				inset 0 0 0 1px color-mix(in srgb, var(--_card-accent) 44%, transparent);
			transform: translateY(-1px);
		}
	}
	@container (max-width: 560px) {
		.installed-card {
			gap: 12px;
			padding: 12px 4px;
			margin: 0 -4px;
			border-radius: 14px;
		}
		.installed-card::after {
			inset-inline-start: 62px;
			inset-inline-end: 4px;
		}
		.installed-card__name {
			font-size: 14.5px;
		}
		.installed-card__header {
			gap: 4px 5px;
		}
		.installed-card__action {
			min-inline-size: 56px;
			--ui-button-height: 29px;
			--ui-button-padding-inline: 13px;
			--ui-button-font-size: 12px;
		}
	}
</style>
