<script setup lang="ts">
	import { Copy, Minus, Square, X } from '@lucide/vue';
	import interact from 'interactjs';
	import { computed, nextTick, ref, watch } from 'vue';
	import { useI18n } from 'vue-i18n';
	import type { LogApi } from '../../log/browser/log-api.js';
	import { PluginView } from '../../plugin/browser/plugin-view-api.js';
	import { UiButton } from '../../ui/browser/ui-base-api.js';
	import { UiLoadingTiles, UiResizeHandle, UiScrollArea, uiResizeEdges } from '../../ui/browser/ui-components-api.js';
	import { useUiMotion } from '../../ui/browser/ui-motion-api.js';
	import WindowTitleControls from './WindowTitleControls.vue';
	import type { DesktopWindow, WindowApi } from './window-api.js';

	const { item, windows, log, blocked } = defineProps<{
		item: DesktopWindow;
		windows: WindowApi;
		log: Pick<LogApi, 'report'>;
		blocked: boolean;
	}>();
	const { t } = useI18n({ useScope: 'global' });
	const { play } = useUiMotion();
	const element = ref<HTMLElement>();
	const title = computed(item.application.label);
	const scrollMode = computed(() =>
		blocked ? 'window' : (item.application.scrollMode ?? (item.application.plugin ? 'content' : 'window')),
	);
	const compact = computed(() => windows.profile.value === 'compact');
	const resizable = computed(() => !compact.value && !item.maximized && !item.closing);
	const focused = computed(() => windows.active.value === item);
	const geometry = computed(() => {
		const { x, y, width, height } = windows.visibleBounds(item);
		return { left: x + 'px', top: y + 'px', width: width + 'px', height: height + 'px', zIndex: item.stack };
	});
	let scroll: { node: HTMLElement; top: number; left: number }[] = [];

	watch(
		() => item.minimized,
		async (minimized) => {
			if (minimized && element.value) {
				// WebKit can reset a scroller inside a hidden container query.
				scroll = [...element.value.querySelectorAll<HTMLElement>('*')]
					.filter((node) => node.scrollTop || node.scrollLeft)
					.map((node) => ({ node, top: node.scrollTop, left: node.scrollLeft }));
				return;
			}
			await nextTick();
			if (item.minimized || item.closing) return;
			for (const { node, top, left } of scroll) if (element.value?.contains(node)) node.scrollTo(left, top);
			scroll = [];
		},
	);

	// 在应用 inert 生效前检查焦点归属。鼠标关闭或焦点已离开窗口时无需交回卡片。
	watch(
		() => item.minimized || item.closing,
		(hidden) => {
			const target = document.activeElement;
			const launcher = item.launcher;
			if (
				hidden &&
				!windows.active.value &&
				target?.matches(':focus-visible') &&
				element.value?.contains(target) &&
				launcher?.isConnected &&
				!launcher.closest('[inert]')
			)
				launcher.focus({ preventScroll: true });
		},
		{ flush: 'sync' },
	);

	watch(
		[focused, () => blocked],
		async ([active]) => {
			if (!active) return;
			await nextTick();
			const root = element.value;
			if (focused.value && root && !root.contains(document.activeElement)) root.focus({ preventScroll: true });
		},
		{ immediate: true },
	);

	watch(
		[element, resizable],
		([root, enabled], _, onCleanup) => {
			if (!root || !enabled) return;
			let changed = false;
			const interaction = interact(root)
				.draggable({
					allowFrom: '.application-window__titlebar',
					ignoreFrom: 'button, a, input, [role=tablist]',
					listeners: {
						move: (event) => {
							const bounds = windows.visibleBounds(item);
							windows.updateBounds(item, { ...bounds, x: bounds.x + event.dx, y: bounds.y + event.dy });
							changed = true;
						},

						end: commit,
					},
				})
				.resizable({
					edges: uiResizeEdges,
					modifiers: [interact.modifiers.restrictSize({ min: { width: 320, height: 240 } })],
					listeners: {
						move: (event) => {
							const bounds = windows.visibleBounds(item);
							windows.updateBounds(item, {
								x: bounds.x + event.deltaRect.left,
								y: bounds.y + event.deltaRect.top,
								width: event.rect.width,
								height: event.rect.height,
							});
							changed = true;
						},

						end: commit,
					},
				});
			onCleanup(() => interaction.unset());

			function commit(): void {
				if (changed) windows.saveBounds(item);
				changed = false;
			}
		},
		{ flush: 'post' },
	);

	function resizeBy(dx: number, dy: number): void {
		const bounds = windows.visibleBounds(item);
		windows.updateBounds(item, { ...bounds, width: bounds.width + dx, height: bounds.height + dy });
		windows.saveBounds(item);
	}

	function enter(target: Element, done: () => void): void {
		play(
			target as HTMLElement,
			[
				{ opacity: 0, scale: '.98' },
				{ opacity: 1, scale: '1' },
			],
			180,
			done,
		);
	}

	function leave(target: Element, done: () => void): void {
		play(
			target as HTMLElement,
			[
				{ opacity: 1, scale: '1' },
				{ opacity: 0, scale: '.98' },
			],
			140,
			done,
		);
	}
</script>

<template>
	<Transition appear :css="false" @enter="enter" @leave="leave" @after-leave="windows.finishExit(item)">
		<section
			v-show="!item.minimized && !item.closing"
			ref="element"
			class="application-window"
			:class="{ 'is-focused': focused, 'is-maximized': item.maximized, 'is-compact': compact }"
			:style="geometry"
			:data-window-id="item.id"
			:inert="item.minimized || item.closing"
			role="region"
			:aria-label="title"
			tabindex="-1"
			@pointerdown="windows.focus(item)"
		>
			<div class="application-window__surface">
				<header
					class="application-window__titlebar"
					@dblclick="
						(event) =>
							!compact &&
							!(event.target as Element).closest('button') &&
							(item.maximized = !item.maximized)
					"
				>
					<WindowTitleControls v-if="item.pluginView" :chrome="item.pluginView.chrome" :title="title">
						<div class="application-window__identity">
							<component
								:is="item.application.icon"
								v-if="item.application.icon"
								:size="16"
								:style="{ color: item.application.color }"
							/>
							<span>{{ title }}</span>
						</div>
					</WindowTitleControls>
					<div v-else class="application-window__identity">
						<component
							:is="item.application.icon"
							v-if="item.application.icon"
							:size="16"
							:style="{ color: item.application.color }"
						/>
						<span>{{ title }}</span>
					</div>
					<div class="application-window__controls">
						<UiButton
							appearance="ghost"
							tone="warning"
							icon-only
							:title="t('desktop.minimize')"
							:aria-label="t('desktop.minimize')"
							@click="item.minimized = true"
							><Minus :stroke-width="2.4" aria-hidden="true"
						/></UiButton>
						<UiButton
							v-if="!compact"
							appearance="ghost"
							tone="success"
							icon-only
							:title="t(item.maximized ? 'desktop.restore' : 'desktop.maximize')"
							:aria-label="t(item.maximized ? 'desktop.restore' : 'desktop.maximize')"
							@click="item.maximized = !item.maximized"
							><component :is="item.maximized ? Copy : Square" :stroke-width="2.4" aria-hidden="true"
						/></UiButton>
						<UiButton
							appearance="ghost"
							tone="danger"
							icon-only
							:loading="item.pluginView?.scope.closePending.value"
							loading-animation="spinner"
							:title="t('closeApplication')"
							:aria-label="t('closeApplication')"
							@click="windows.requestClose(item)"
							><X :stroke-width="2.4" aria-hidden="true"
						/></UiButton>
					</div>
				</header>
				<UiScrollArea
					class="application-window__body"
					:data-scroll-mode="scrollMode"
					:overflow="scrollMode === 'window' ? 'auto' : 'hidden'"
					:gutter="scrollMode === 'window' ? item.application.scrollbarGutter : undefined"
				>
					<slot v-if="blocked" name="blocked" />
					<PluginView
						v-else-if="item.application.plugin && item.pluginView"
						:key="item.pluginView.key"
						:entry="item.application.plugin"
						:scope="item.pluginView.scope"
						:api="item.pluginView.api"
						:log="log"
					/>
					<UiLoadingTiles
						v-else-if="item.application.plugin"
						class="application-window__resume"
						:label="t('desktop.reopening', { title })"
					/>
					<slot v-else />
				</UiScrollArea>
			</div>
			<UiResizeHandle v-if="resizable" edges :label="t('desktop.resize', { title })" @resize="resizeBy" />
		</section>
	</Transition>
</template>

<style scoped>
	.application-window {
		position: absolute;
		inset: 0 auto auto 0;
		display: flex;
		flex-direction: column;
		pointer-events: auto;
		border: 1px solid var(--_window-border, var(--ui-border));
		border-radius: var(--ui-window-radius, 20px);
		/* 活动窗口已有 is-focused 边框与阴影，焦点交接不叠加浏览器默认外框。 */
		outline: none;
		background: var(--ui-surface);
		box-shadow: 0 16px 54px var(--_window-shadow, #15132d18);
	}
	:where([data-ui-mode='dark']:not([data-ui-theme-mode='light']), [data-ui-theme-mode='dark']) .application-window {
		--_window-border: color-mix(in srgb, var(--ui-text) 22%, var(--ui-border));
		--_window-focused-border: color-mix(in srgb, var(--ui-primary) 32%, var(--_window-border));
		--_window-shadow: #0007;
		--_window-focused-shadow: #0009;
	}
	.application-window__surface {
		display: flex;
		flex: 1;
		flex-direction: column;
		min-width: 0;
		min-height: 0;
		overflow: hidden;
		border-radius: inherit;
	}
	.application-window.is-focused {
		border-color: var(--_window-focused-border, var(--ui-border));
		box-shadow:
			0 24px 80px var(--_window-focused-shadow, #17132d2b),
			0 0 0 1px color-mix(in srgb, var(--ui-primary) 12%, transparent);
	}
	.application-window__titlebar {
		--_titlebar-height: var(--ui-window-titlebar-height, 44px);
		--_titlebar-safe-top: 0px;
		--ui-button-height: min(36px, calc(var(--_titlebar-height) - 6px));
		display: flex;
		flex-shrink: 0;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
		height: calc(var(--_titlebar-height) + var(--_titlebar-safe-top));
		padding: 0 8px 0 14px;
		background: var(--ui-window-header, light-dark(#eeebf2ee, #282431));
		border-bottom: 1px solid var(--ui-border);
		user-select: none;
		touch-action: none;
	}
	.application-window__titlebar:has(.window-tabs) {
		--_window-tab-surface: var(--ui-surface);
		--_window-tab-join-height: 3px;
		--ui-button-height: min(36px, calc(var(--_titlebar-height) - 7px));
		align-items: stretch;
		gap: 6px;
		padding: calc(3px + var(--_titlebar-safe-top)) 6px var(--_window-tab-join-height) 0;
		border-bottom: 0;
		background:
			linear-gradient(
				to top,
				var(--_window-tab-surface) var(--_window-tab-join-height),
				transparent var(--_window-tab-join-height)
			),
			color-mix(in srgb, var(--ui-window-header, var(--ui-surface)) 88%, var(--ui-text));
	}
	.application-window__titlebar:has(.window-tabs) .application-window__controls {
		align-self: center;
	}
	.application-window__identity {
		display: flex;
		align-items: center;
		gap: 8px;
		min-width: 0;
		font-size: 13px;
		font-weight: 520;
	}
	.application-window__identity > svg {
		box-sizing: content-box;
		flex: none;
		padding: 4px;
		border-radius: 6px;
		background: color-mix(in srgb, currentColor 10%, transparent);
	}
	.application-window__identity span {
		overflow: hidden;
		white-space: nowrap;
		text-overflow: ellipsis;
	}
	.application-window__controls {
		--_window-control-dot-size: 14px;
		--ui-button-height: 26px;
		--ui-button-radius: 50%;
		--ui-button-font-size: 11px;
		--ui-button-text: #261a1e;
		--ui-button-background: transparent;
		--ui-button-background-image: none;
		--ui-button-hover-background: transparent;
		--ui-button-active-background: transparent;
		--ui-button-border: transparent;
		--ui-button-hover-border: transparent;
		--ui-button-shadow: none;
		--ui-button-focus-shadow: none;
		--ui-button-backdrop-filter: none;
		display: flex;
		align-items: center;
		flex-shrink: 0;
	}
	.application-window__controls > .ui-button {
		isolation: isolate;
	}
	.application-window__controls > .ui-button[data-tone='warning'] {
		--_window-control-color: var(--ui-window-minimize-color, #f6bc42);
	}
	.application-window__controls > .ui-button[data-tone='success'] {
		--_window-control-color: var(--ui-window-maximize-color, #37c764);
	}
	.application-window__controls > .ui-button[data-tone='danger'] {
		--_window-control-color: var(--ui-window-close-color, #f56861);
	}
	.application-window__controls > .ui-button::before {
		position: absolute;
		inset: 0;
		z-index: -1;
		box-sizing: border-box;
		width: var(--_window-control-dot-size);
		height: var(--_window-control-dot-size);
		margin: auto;
		border: 1px solid rgb(0 0 0 / 12%);
		border-radius: 50%;
		background: var(--_window-control-color);
		pointer-events: none;
		content: '';
	}
	.application-window__controls > .ui-button:not(:disabled):hover::before {
		filter: brightness(1.07);
	}
	.application-window__controls > .ui-button:not(:disabled):active::before {
		filter: brightness(0.85);
	}
	.application-window__controls > .ui-button :deep(svg) {
		width: 1em;
		height: 1em;
	}
	.application-window__controls > .ui-button:focus-visible {
		outline-offset: -2px;
	}
	@media (pointer: coarse), (hover: none) {
		.application-window__controls {
			--_window-control-dot-size: 18px;
			--ui-button-height: min(36px, calc(var(--_titlebar-height) - 6px));
			--ui-button-font-size: 12px;
		}
	}
	@media (forced-colors: active) {
		.application-window__controls > .ui-button::before {
			display: none;
		}
	}
	.application-window__body {
		flex: 1;
	}
	.application-window__resume {
		min-block-size: 100%;
		align-content: center;
	}

	.application-window.is-compact,
	.application-window.is-compact.is-focused {
		border: 0;
		border-radius: 0;
		box-shadow: none;
	}
	.is-compact .application-window__titlebar {
		--_titlebar-height: var(--ui-compact-window-titlebar-height, 36px);
		--_titlebar-safe-top: env(safe-area-inset-top);
		--ui-button-height: min(34px, calc(var(--_titlebar-height) - 4px));
		padding-top: env(safe-area-inset-top);
		padding-left: max(14px, env(safe-area-inset-left));
		padding-right: max(10px, env(safe-area-inset-right));
	}
	.is-compact .application-window__titlebar:has(.window-tabs) {
		--_window-tab-close-height: min(28px, calc(var(--_titlebar-height) - 6px));
		--_window-tab-join-height: 2px;
		gap: 3px;
		padding-block-start: calc(1px + var(--_titlebar-safe-top));
		padding-inline: max(3px, env(safe-area-inset-left)) max(3px, env(safe-area-inset-right));
	}
	.is-compact .application-window__body {
		padding: 0 env(safe-area-inset-right) env(safe-area-inset-bottom) env(safe-area-inset-left);
	}
</style>
