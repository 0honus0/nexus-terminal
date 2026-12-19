<script setup lang="ts">
	import { Check, Monitor, Moon, Sun } from '@lucide/vue';
	import { useEventListener } from '@vueuse/core';
	import { ref } from 'vue';
	import { useI18n } from 'vue-i18n';
	import { useDismissLayer } from '../../ui/ui-dismiss-layer-api.js';
	import type { DesktopStyle } from './desktop-style.js';

	type ThemeMode = 'system' | 'light' | 'dark';
	type WallpaperKind = 'silk' | 'grid' | 'dunes' | 'minimal';

	const props = defineProps<{
		trigger?: HTMLElement;
		styleValue: DesktopStyle;
		theme?: ThemeMode;
		wallpaper?: WallpaperKind;
	}>();
	const emit = defineEmits<{
		'update:styleValue': [value: DesktopStyle];
		'update:theme': [value: ThemeMode];
		'update:wallpaper': [value: WallpaperKind];
	}>();
	const open = defineModel<boolean>('open', { required: true });
	const { t } = useI18n({ useScope: 'global' });
	const panel = ref<HTMLElement>();

	const styles: readonly {
		id: DesktopStyle;
		canvas: string;
		cardA: string;
		cardB: string;
	}[] = [
		{
			id: 'pastel',
			canvas: 'linear-gradient(150deg, #f5f2fa, #eaeff9)',
			cardA: 'linear-gradient(150deg, #faedf3, #edd4e2)',
			cardB: 'linear-gradient(150deg, #eff7ff, #d4e6fc)',
		},
		{
			id: 'glass',
			canvas: 'linear-gradient(135deg, #b89ef9, #7fd3f7)',
			cardA: 'rgba(255, 255, 255, 0.78)',
			cardB: 'rgba(255, 255, 255, 0.56)',
		},
		{
			id: 'ceramic',
			canvas: '#eef1f8',
			cardA: '#ffffff',
			cardB: '#e8eefc',
		},
		{
			id: 'cream',
			canvas: 'linear-gradient(150deg, #faf4eb, #ece1d0)',
			cardA: 'linear-gradient(150deg, #fbede8, #efd4ca)',
			cardB: 'linear-gradient(150deg, #eff6f0, #d8e8dc)',
		},
	];

	const modes: readonly { id: ThemeMode; icon: typeof Sun }[] = [
		{ id: 'light', icon: Sun },
		{ id: 'dark', icon: Moon },
		{ id: 'system', icon: Monitor },
	];

	const wallpapers: readonly WallpaperKind[] = ['silk', 'grid', 'dunes', 'minimal'];

	useDismissLayer(
		() => open.value,
		() => {
			if (!open.value) return false;
			open.value = false;
			return true;
		},
		'overlay',
	);

	useEventListener(
		'pointerdown',
		(event) => {
			if (!open.value || !(event.target instanceof Node)) return;
			if (panel.value?.contains(event.target) || props.trigger?.contains(event.target)) return;
			open.value = false;
		},
		{ capture: true },
	);

	useEventListener('keydown', (event) => {
		if (!open.value || event.key !== 'Escape') return;
		event.stopPropagation();
		open.value = false;
		props.trigger?.focus({ preventScroll: true });
	});
</script>

<template>
	<div
		v-if="open"
		ref="panel"
		class="desktop-style-popover"
		role="dialog"
		:aria-label="t('desktop.styleTitle')"
		data-ui-selection="none"
	>
		<section class="desktop-style-section">
			<h3 class="desktop-style-heading">{{ t('desktop.styleTitle') }}</h3>
			<div class="desktop-style-grid" role="group" :aria-label="t('desktop.styleTitle')">
				<button
					v-for="item in styles"
					:key="item.id"
					type="button"
					class="desktop-style-card"
					:aria-pressed="styleValue === item.id"
					@click="emit('update:styleValue', item.id)"
				>
					<span class="desktop-style-thumb" :style="{ background: item.canvas }" aria-hidden="true">
						<i :style="{ background: item.cardA }" />
						<i :style="{ background: item.cardB }" />
					</span>
					<span class="desktop-style-meta">
						<strong>{{ t(`desktop.styles.${item.id}`) }}</strong>
						<span>{{ t(`desktop.styles.${item.id}Desc`) }}</span>
					</span>
					<Check v-if="styleValue === item.id" class="desktop-style-check" :size="12" aria-hidden="true" />
				</button>
			</div>
		</section>

		<section v-if="theme" class="desktop-style-section">
			<h3 class="desktop-style-heading">{{ t('settings.mode') }}</h3>
			<div class="desktop-mode-row" role="group" :aria-label="t('settings.mode')">
				<button
					v-for="item in modes"
					:key="item.id"
					type="button"
					class="desktop-mode-btn"
					:aria-pressed="theme === item.id"
					@click="emit('update:theme', item.id)"
				>
					<component :is="item.icon" :size="14" aria-hidden="true" />
					<span>{{ t(`settings.appearance.${item.id}`) }}</span>
				</button>
			</div>
		</section>

		<section v-if="wallpaper" class="desktop-style-section">
			<h3 class="desktop-style-heading">{{ t('settings.appearance.wallpaper') }}</h3>
			<div class="desktop-wallpaper-row" role="group" :aria-label="t('settings.appearance.wallpaper')">
				<button
					v-for="item in wallpapers"
					:key="item"
					type="button"
					class="desktop-wallpaper-btn"
					:aria-pressed="wallpaper === item"
					@click="emit('update:wallpaper', item)"
				>
					<span class="desktop-wallpaper-swatch" :data-wallpaper="item" aria-hidden="true" />
					<span>{{ t(`settings.appearance.wallpapers.${item}`) }}</span>
				</button>
			</div>
		</section>
	</div>
</template>

<style scoped>
	.desktop-style-popover {
		position: absolute;
		bottom: calc(100% + 10px);
		left: 50%;
		z-index: 36;
		width: min(364px, calc(100vw - 24px));
		padding: 14px;
		border: 1px solid var(--ui-desktop-pill-border, var(--ui-border));
		border-radius: 22px;
		background: var(--ui-desktop-pill-bg, color-mix(in srgb, var(--ui-surface) 92%, transparent));
		box-shadow: var(
			--ui-desktop-pill-shadow,
			0 18px 46px -8px light-dark(rgba(36, 26, 68, 0.2), rgba(0, 0, 0, 0.56))
		);
		backdrop-filter: var(--ui-desktop-pill-blur, blur(24px));
		-webkit-backdrop-filter: var(--ui-desktop-pill-blur, blur(24px));
		color: var(--ui-text);
		display: grid;
		gap: 13px;
		transform: translateX(-50%);
		animation: popover-in calc(180ms * var(--ui-motion-factor, 1) / var(--ui-motion-speed, 1))
			cubic-bezier(0.22, 1, 0.36, 1);
	}
	@keyframes popover-in {
		from {
			opacity: 0;
			transform: translate3d(-50%, 8px, 0) scale3d(0.97, 0.97, 1);
		}
		to {
			opacity: 1;
			transform: translate3d(-50%, 0, 0) scale3d(1, 1, 1);
		}
	}
	.desktop-style-section {
		display: grid;
		gap: 8px;
	}
	.desktop-style-heading {
		margin: 0;
		padding-inline: 2px;
		font-size: 11.5px;
		font-weight: 560;
		color: var(--ui-muted);
		letter-spacing: 0.02em;
	}
	.desktop-style-grid {
		display: grid;
		grid-template-columns: repeat(2, minmax(0, 1fr));
		gap: 8px;
	}
	.desktop-style-card {
		position: relative;
		display: flex;
		align-items: center;
		gap: 9px;
		min-width: 0;
		padding: 8px 9px;
		border: 1px solid color-mix(in srgb, var(--ui-border) 78%, transparent);
		border-radius: 15px;
		background: color-mix(in srgb, var(--ui-surface) 78%, transparent);
		box-shadow: inset 0 1px 0 var(--ui-tile-rim, rgba(255, 255, 255, 0.65));
		color: var(--ui-text);
		text-align: start;
		cursor: pointer;
		transition:
			border-color var(--ui-motion-duration),
			background var(--ui-motion-duration),
			transform var(--ui-motion-duration);
	}
	.desktop-style-card:hover {
		border-color: color-mix(in srgb, var(--ui-primary) 55%, var(--ui-border));
	}
	.desktop-style-card:active {
		transform: scale(0.98);
	}
	.desktop-style-card[aria-pressed='true'] {
		border-color: var(--ui-primary);
		background: color-mix(in srgb, var(--ui-primary) 10%, var(--ui-surface));
		box-shadow:
			0 0 0 2.5px color-mix(in srgb, var(--ui-primary) 18%, transparent),
			inset 0 1px 0 var(--ui-tile-rim, rgba(255, 255, 255, 0.75));
	}
	.desktop-style-thumb {
		width: 38px;
		height: 30px;
		flex: none;
		padding: 4px;
		border-radius: 9px;
		border: 1px solid rgba(0, 0, 0, 0.08);
		display: grid;
		grid-template-columns: 1fr 1fr;
		gap: 3px;
		box-shadow: inset 0 1px 0 rgba(255, 255, 255, 0.65);
	}
	.desktop-style-thumb i {
		display: block;
		width: 100%;
		height: 100%;
		border-radius: 4px;
		box-shadow: 0 1px 3px rgba(24, 20, 48, 0.12);
	}
	.desktop-style-meta {
		display: grid;
		min-width: 0;
		gap: 1px;
	}
	.desktop-style-meta strong {
		font-size: 12.5px;
		font-weight: 600;
		line-height: 1.2;
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}
	.desktop-style-meta span {
		font-size: 10.5px;
		color: var(--ui-muted);
		line-height: 1.2;
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}
	.desktop-style-check {
		position: absolute;
		top: 6px;
		right: 6px;
		width: 16px;
		height: 16px;
		padding: 2px;
		border-radius: 50%;
		background: var(--ui-primary);
		color: var(--ui-primary-text);
		stroke-width: 3;
	}
	.desktop-mode-row {
		display: grid;
		grid-template-columns: repeat(3, minmax(0, 1fr));
		gap: 6px;
	}
	.desktop-mode-btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		gap: 5px;
		min-height: 34px;
		padding: 0 8px;
		border: 1px solid color-mix(in srgb, var(--ui-border) 78%, transparent);
		border-radius: 12px;
		background: color-mix(in srgb, var(--ui-surface) 74%, transparent);
		color: var(--ui-muted);
		font-size: 12px;
		font-weight: 520;
		cursor: pointer;
		transition:
			border-color var(--ui-motion-duration),
			background var(--ui-motion-duration),
			color var(--ui-motion-duration);
	}
	.desktop-mode-btn:hover {
		color: var(--ui-text);
		border-color: color-mix(in srgb, var(--ui-primary) 50%, var(--ui-border));
	}
	.desktop-mode-btn[aria-pressed='true'] {
		border-color: var(--ui-primary);
		background: color-mix(in srgb, var(--ui-primary) 13%, var(--ui-surface));
		color: var(--ui-primary);
		font-weight: 600;
	}
	.desktop-wallpaper-row {
		display: grid;
		grid-template-columns: repeat(4, minmax(0, 1fr));
		gap: 6px;
	}
	.desktop-wallpaper-btn {
		display: grid;
		justify-items: center;
		gap: 4px;
		padding: 5px 4px 6px;
		border: 1px solid color-mix(in srgb, var(--ui-border) 72%, transparent);
		border-radius: 12px;
		background: color-mix(in srgb, var(--ui-surface) 70%, transparent);
		color: var(--ui-muted);
		font-size: 10.5px;
		font-weight: 500;
		cursor: pointer;
		transition:
			border-color var(--ui-motion-duration),
			background var(--ui-motion-duration),
			color var(--ui-motion-duration);
	}
	.desktop-wallpaper-btn:hover {
		color: var(--ui-text);
		border-color: color-mix(in srgb, var(--ui-primary) 50%, var(--ui-border));
	}
	.desktop-wallpaper-btn[aria-pressed='true'] {
		border-color: var(--ui-primary);
		background: color-mix(in srgb, var(--ui-primary) 11%, var(--ui-surface));
		color: var(--ui-primary);
		font-weight: 600;
	}
	.desktop-wallpaper-swatch {
		width: 100%;
		height: 24px;
		border-radius: 7px;
		border: 1px solid color-mix(in srgb, var(--ui-border) 70%, transparent);
	}
	.desktop-wallpaper-swatch[data-wallpaper='silk'] {
		background: var(--ui-wallpaper-silk);
		background-size: cover;
	}
	.desktop-wallpaper-swatch[data-wallpaper='grid'] {
		background: var(--ui-wallpaper-grid);
		background-size:
			8px 8px,
			cover,
			cover,
			cover,
			cover;
	}
	.desktop-wallpaper-swatch[data-wallpaper='dunes'] {
		background: var(--ui-wallpaper-dunes);
		background-size: cover;
	}
	.desktop-wallpaper-swatch[data-wallpaper='minimal'] {
		background: var(--ui-wallpaper-minimal);
		background-size: cover;
	}
</style>
