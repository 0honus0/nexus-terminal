<script setup lang="ts">
	import { Copy, Minus, Square, X } from '@lucide/vue';
	import { useTimeoutFn } from '@vueuse/core';
	import interact from 'interactjs';
	import { computed, nextTick, ref, useTemplateRef, watch } from 'vue';
	import { useI18n } from 'vue-i18n';
	import type { LogApi } from '../../platform/log/log-api.js';
	import { PluginView } from '../../plugin/runtime/plugin-view-api.js';
	import { provideDismissLayers } from '../../ui/ui-dismiss-layer-api.js';
	import { UiButton } from '../../ui/ui-base-api.js';
	import { UiLoadingTiles, UiResizeHandle, UiScrollArea, uiResizeEdges } from '../../ui/ui-components-api.js';
	import { finishUiMotion, useUiMotion } from '../../ui/ui-motion-api.js';
	import WindowTitleControls from './WindowTitleControls.vue';
	import type { DesktopWindow, WindowApi } from './window-api.js';

	const { item, windows, log, blocked } = defineProps<{
		item: DesktopWindow;
		windows: WindowApi;
		log: Pick<LogApi, 'report'>;
		blocked: boolean;
	}>();
	item.dismissLayers = provideDismissLayers();
	const { t } = useI18n({ useScope: 'global' });
	const { play, fadeIn, enabled: motionEnabled } = useUiMotion();
	const element = ref<HTMLElement>();
	const body = useTemplateRef<InstanceType<typeof UiScrollArea>>('body');
	const title = computed(item.application.label);
	const pageStyle = computed(() => {
		const background = blocked ? undefined : item.application.plugin?.pageBackground;
		if (!background || background === 'inherit') return;
		return {
			'--ui-page-background': background === 'solid' ? 'var(--ui-surface)' : background.custom,
			'--ui-page-backdrop': 'none',
		};
	});
	const scrollMode = computed(() =>
		blocked ? 'window' : (item.application.scrollMode ?? (item.application.plugin ? 'content' : 'window')),
	);
	const compact = computed(() => windows.profile.value === 'compact');
	const resizable = computed(() => !compact.value && !item.maximized && !item.closing);
	const focused = computed(() => windows.active.value === item);
	const closePending = computed(() => !item.closing && !!item.pluginView?.scope.closePending.value);
	const {
		isPending: waitingToShowCloseSpinner,
		start: delayCloseSpinner,
		stop: cancelCloseSpinner,
	} = useTimeoutFn(() => {}, 250, { immediate: false });
	const showCloseSpinner = computed(() => closePending.value && !waitingToShowCloseSpinner.value);
	const bounds = computed(() => windows.visibleBounds(item));
	const geometry = computed(() => {
		const { x, y, width, height } = bounds.value;
		return { left: x + 'px', top: y + 'px', width: width + 'px', height: height + 'px', zIndex: item.stack };
	});
	let scroll: { node: HTMLElement; top: number; left: number }[] = [];
	let finishVisibilityMotion: (() => void) | undefined;
	let finishBoundsMotion: (() => void) | undefined;

	watch(closePending, (pending) => (pending ? delayCloseSpinner() : cancelCloseSpinner()), {
		immediate: true,
		flush: 'sync',
	});

	watch(
		() => item.pluginView?.chrome.tabs.value?.activeId,
		(activeId, previousId) => {
			if (activeId === undefined || previousId === undefined || blocked || item.minimized || item.closing) return;
			const content = body.value?.$el as HTMLElement | undefined;
			if (content) fadeIn(content);
		},
		{ flush: 'post' },
	);

	watch(
		[() => item.maximized, bounds, () => item.minimized || item.closing],
		async ([maximized, , hidden], [wasMaximized, , wasHidden], onCleanup) => {
			const root = element.value;
			const animate =
				maximized !== wasMaximized && !hidden && !wasHidden && !compact.value && motionEnabled.value;
			const from = animate ? root?.getBoundingClientRect() : undefined;
			finishBoundsMotion?.();
			finishBoundsMotion = undefined;
			if (!root || !from?.width || !from.height) return;
			finishVisibilityMotion?.();

			let stale = false;
			onCleanup(() => {
				stale = true;
			});
			await nextTick();
			if (stale || element.value !== root || !motionEnabled.value) return;

			// 内容先按目标尺寸布局，再从窗口当前可见的位置和尺寸播放过渡。
			const to = root.getBoundingClientRect();
			if (!to.width || !to.height) return;
			const scaleX = from.width / to.width;
			const scaleY = from.height / to.height;
			const x = from.left - to.left + (from.width - to.width) / 2;
			const y = from.top - to.top + (from.height - to.height) / 2;
			if (!x && !y && scaleX === 1 && scaleY === 1) return;

			finishBoundsMotion = play(
				root,
				[{ transform: `translate(${x}px, ${y}px) scale(${scaleX}, ${scaleY})` }, { transform: 'none' }],
				240,
			);
		},
	);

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
				launcher?.isConnected
			) {
				void nextTick(() => {
					if (!windows.active.value && launcher.isConnected && !launcher.closest('[inert]'))
						launcher.focus({ preventScroll: true });
				});
			}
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
		// 切换分档后旧手势仍持有原窗口的坐标，需要解绑并重新注册。
		[element, resizable, windows.profile],
		([root, enabled], _, onCleanup) => {
			if (!root || !enabled) return;
			// 指针在窗口外松开时可能丢失抬起事件。无按键的后续移动不能改变已调好的边界。
			const dragHeader = '.application-window__titlebar';
			const dragIgnored = 'button, a, input, [role=tablist]';
			const interaction = interact(root)
				.on('down', ({ target, button }) => {
					if (button > 0 || !(target instanceof Element)) return;
					if (
						target.matches('[data-ui-resize-edges]') ||
						(target.closest(dragHeader) && !target.closest(dragIgnored))
					)
						finishUiMotion(root);
				})
				.draggable({
					allowFrom: dragHeader,
					ignoreFrom: dragIgnored,
					listeners: {
						move: (event) => {
							if (event.buttons === 0) return event.interaction.end();
							const bounds = windows.visibleBounds(item);
							windows.updateBounds(item, { ...bounds, x: bounds.x + event.dx, y: bounds.y + event.dy });
						},

						end: commit,
					},
				})
				.resizable({
					edges: uiResizeEdges,
					modifiers: [
						interact.modifiers.restrictEdges({ outer: 'parent' }),
						interact.modifiers.restrictSize({
							min: { width: windows.minimumWidth(item.application), height: 240 },
						}),
					],
					listeners: {
						move: (event) => {
							if (event.buttons === 0) return event.interaction.end();
							const bounds = windows.visibleBounds(item);
							windows.updateBounds(item, {
								x: bounds.x + event.deltaRect.left,
								y: bounds.y + event.deltaRect.top,
								width: event.rect.width,
								height: event.rect.height,
							});
						},

						end: commit,
					},
				});
			onCleanup(() => interaction.unset());

			function commit(): void {
				windows.saveBounds(item);
			}
		},
		{ flush: 'post' },
	);

	function resizeBy(dx: number, dy: number): void {
		windows.resizeFromCorner(item, dx, dy);
	}

	function enter(target: Element, done: () => void): void {
		finishVisibilityMotion = play(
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
		finishVisibilityMotion = play(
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
			:inert="item.minimized || item.closing || (compact && !focused)"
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
					<WindowTitleControls
						v-if="item.pluginView"
						:compact="compact"
						:chrome="item.pluginView.chrome"
						:title="title"
					>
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
					<div class="application-window__controls window-titlebar-actions">
						<UiButton
							appearance="ghost"
							tone="warning"
							icon-only
							:title="t('desktop.minimize')"
							:aria-label="t('desktop.minimize')"
							@click="item.minimized = true"
							><Minus aria-hidden="true"
						/></UiButton>
						<UiButton
							v-if="!compact"
							appearance="ghost"
							tone="success"
							icon-only
							:title="t(item.maximized ? 'desktop.restore' : 'desktop.maximize')"
							:aria-label="t(item.maximized ? 'desktop.restore' : 'desktop.maximize')"
							@click="item.maximized = !item.maximized"
							><component :is="item.maximized ? Copy : Square" aria-hidden="true"
						/></UiButton>
						<UiButton
							appearance="ghost"
							tone="danger"
							icon-only
							:loading="showCloseSpinner"
							loading-animation="spinner"
							loading-focusable
							:aria-disabled="closePending || undefined"
							:aria-busy="closePending || undefined"
							:title="t('closeApplication')"
							:aria-label="t('closeApplication')"
							@click="windows.requestClose(item)"
							><X aria-hidden="true"
						/></UiButton>
					</div>
				</header>
				<UiScrollArea
					ref="body"
					class="application-window__body"
					data-ui-page-background="window"
					:style="pageStyle"
					content-class="application-window__content"
					:data-scroll-mode="scrollMode"
					:aria-label="scrollMode === 'window' ? title : undefined"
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
					<UiLoadingTiles v-else-if="item.application.plugin" :label="t('desktop.reopening', { title })" />
					<slot v-else />
				</UiScrollArea>
			</div>
			<UiResizeHandle v-if="resizable" edges :label="t('ui.resize', { title })" @resize="resizeBy" />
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
	.application-window.is-maximized,
	.application-window.is-maximized.is-focused {
		border: 0;
		border-radius: 0;
		box-shadow: none;
	}
	.application-window__titlebar {
		--_titlebar-height: var(--ui-window-titlebar-height, 44px);
		--_titlebar-safe-top: 0px;
		--_titlebar-tab-inset: 0px;
		--_titlebar-action-size: 28px;
		--_titlebar-action-circle: 28px;
		--_titlebar-action-icon: 14px;
		--ui-button-height: min(36px, calc(var(--_titlebar-height) - 6px));
		display: flex;
		flex-shrink: 0;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
		height: calc(var(--_titlebar-height) + var(--_titlebar-safe-top));
		padding: var(--_titlebar-safe-top) 10px 0 15px;
		background: var(--ui-window-header, color-mix(in srgb, var(--ui-surface) 94%, var(--ui-background)));
		border-bottom: 1px solid color-mix(in srgb, var(--ui-border) 55%, transparent);
		user-select: none;
		touch-action: none;
	}
	.is-maximized .application-window__titlebar {
		--_titlebar-height: var(--ui-maximized-window-titlebar-height, 38px);
		padding: var(--_titlebar-safe-top) 12px 0 18px;
		background: var(
			--ui-window-header,
			light-dark(
				color-mix(in srgb, var(--ui-primary) 3.5%, #faf9fd),
				color-mix(in srgb, var(--ui-primary) 6%, #1c1926)
			)
		);
		border-bottom-color: color-mix(in srgb, var(--ui-border) 34%, transparent);
	}
	.application-window__titlebar:has(.window-tabs) {
		--_window-tab-surface: var(--ui-surface);
		--_window-tab-top-inset: 6px;
		--_titlebar-tab-inset: max(var(--_window-tab-top-inset), var(--_titlebar-height) - 36px);
		--ui-button-height: min(36px, calc(var(--_titlebar-height) - 7px));
		align-items: stretch;
		gap: 6px;
		/* 标题栏增高时把空间留在标签上方，标签行保持贴合内容区。 */
		padding: calc(var(--_titlebar-safe-top) + var(--_titlebar-tab-inset)) 8px 0 0;
		border-bottom: 0;
		background: color-mix(in srgb, var(--ui-window-header, var(--ui-background)) 88%, var(--ui-text) 5%);
	}
	.application-window__identity {
		display: flex;
		align-items: center;
		gap: 8px;
		min-width: 0;
		font-size: 13px;
		font-weight: 600;
		letter-spacing: -0.01em;
		color: var(--ui-text);
	}
	.application-window__identity > svg {
		box-sizing: content-box;
		flex: none;
		padding: 4.5px;
		border-radius: 8px;
		background: color-mix(in srgb, currentColor 11%, transparent);
		box-shadow: inset 0 0 0 1px color-mix(in srgb, currentColor 14%, transparent);
	}
	.application-window__identity span {
		overflow: hidden;
		white-space: nowrap;
		text-overflow: ellipsis;
	}
	.application-window__titlebar :deep(.window-titlebar-actions) {
		position: relative;
		/* 标签靠下贴合内容区，操作按钮对齐标题栏中线。 */
		inset-block-start: calc(var(--_titlebar-tab-inset) / -2);
		display: flex;
		align-items: center;
		align-self: center;
		flex: none;
		gap: 4px;
	}
	.application-window__titlebar :deep(.window-titlebar-actions > [data-ui='button']) {
		--ui-button-height: var(--_titlebar-action-size);
		--ui-button-font-size: 12px;
		--ui-button-radius: var(--ui-control-radius, 8px);
		--ui-button-text: color-mix(in srgb, var(--ui-text) 64%, var(--ui-muted));
		--ui-button-background: transparent;
		--ui-button-background-image: none;
		--ui-button-hover-background: color-mix(
			in srgb,
			var(--_titlebar-action-accent, var(--ui-text)) 13%,
			transparent
		);
		--ui-button-active-background: color-mix(
			in srgb,
			var(--_titlebar-action-accent, var(--ui-text)) 20%,
			transparent
		);
		--ui-button-border: transparent;
		--ui-button-hover-border: transparent;
		--ui-button-shadow: none;
		--ui-button-focus-shadow: none;
		--ui-button-backdrop-filter: none;
		--ui-button-disabled-background: transparent;
		--ui-button-disabled-border: transparent;
		--ui-button-disabled-backdrop-filter: none;
		--ui-button-disabled-text: var(--ui-muted);
		--ui-button-disabled-opacity: 0.55;
	}
	.application-window__titlebar :deep(.window-titlebar-actions > [data-ui-icon-only]) {
		--_titlebar-action-inset: calc((var(--ui-button-height) - var(--_titlebar-action-circle)) / 2);
		--ui-button-font-size: var(--_titlebar-action-icon);
		--ui-button-radius: 999px;
		/* 透明边缘保留完整的点击区域。 */
		border-width: var(--_titlebar-action-inset);
		background-clip: padding-box;
	}
	.application-window__titlebar :deep(.window-titlebar-actions > [data-ui-icon-only] svg) {
		inline-size: var(--_titlebar-action-icon);
		block-size: var(--_titlebar-action-icon);
		stroke-width: 1.85;
	}
	.application-window__controls > [data-ui='button'][data-tone='warning'] {
		--_titlebar-action-accent: var(--ui-window-minimize-color, var(--ui-warning));
	}
	.application-window__controls > [data-ui='button'][data-tone='success'] {
		--_titlebar-action-accent: var(--ui-window-maximize-color, var(--ui-success));
	}
	.application-window__controls > [data-ui='button'][data-tone='danger'] {
		--_titlebar-action-accent: var(--ui-window-close-color, var(--ui-danger));
	}
	.application-window__titlebar
		:deep(
			.window-titlebar-actions
				> [data-ui='button']:not(:disabled, [aria-disabled='true']):is(:hover, :focus-visible)
		) {
		--ui-button-text: var(--_titlebar-action-accent, var(--ui-text));
	}
	.application-window__titlebar :deep(.window-titlebar-actions > [data-ui='button'][aria-expanded='true']) {
		--ui-button-background: color-mix(in srgb, var(--ui-primary) 17%, transparent);
		--ui-button-hover-background: var(--ui-button-background);
		--ui-button-active-background: var(--ui-button-background);
	}
	.application-window__titlebar
		:deep(.window-titlebar-actions > [data-ui='button'][aria-expanded='true']:not(:focus-visible)) {
		outline: 1px solid color-mix(in srgb, var(--ui-primary) 45%, transparent);
		outline-offset: -1px;
	}
	.application-window__titlebar :deep(.window-titlebar-actions > [data-ui='button']:focus-visible) {
		outline-offset: -2px;
	}
	.application-window__titlebar
		:deep(.window-titlebar-actions > [data-ui-icon-only]:is(:focus-visible, [aria-expanded='true'])) {
		outline-offset: calc(-1 * var(--_titlebar-action-inset));
	}
	@media (pointer: coarse), (hover: none) {
		.application-window__titlebar {
			--_titlebar-action-size: min(34px, calc(var(--_titlebar-height) - 4px));
		}
	}
	@media (forced-colors: active) {
		.application-window__titlebar :deep(.window-titlebar-actions > [data-ui-icon-only]) {
			--_titlebar-action-inset: 1px;
		}
	}
	.application-window__body {
		flex: 1;
	}
	/* 单列网格让应用背景铺满整窗高度。 */
	.application-window__body[data-scroll-mode='window'] :deep(.application-window__content) {
		display: grid;
		grid-template-columns: minmax(0, 1fr);
		min-block-size: 100%;
	}
	/* 容器查询配合自动外边距时仍铺满可用空间，固定外边距计入宽度。应用可自行指定尺寸。 */
	:global(:where(.application-window__body[data-scroll-mode='window'] .application-window__content > :only-child)) {
		inline-size: -webkit-fill-available;
		inline-size: stretch;
	}
	/* 只在独占等待时补齐高度链。普通页面仍按内容自然增高，列表和弹层的局部等待不参与。 */
	.application-window__body[data-scroll-mode='window']
		:deep(
			.application-window__content:has(
				> [data-ui='loading-tiles']:only-child,
				> :only-child > [data-ui='loading-tiles']:only-child
			)
		) {
		block-size: 100%;
	}
	.application-window__body[data-scroll-mode='content']
		:deep(> :only-child:is([data-ui='loading-tiles'], :has(> [data-ui='loading-tiles']:only-child))),
	.application-window__body[data-scroll-mode='window']
		:deep(
			.application-window__content
				> :only-child:is([data-ui='loading-tiles'], :has(> [data-ui='loading-tiles']:only-child))
		) {
		display: grid;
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
		touch-action: pan-x;
		--_titlebar-height: var(--ui-compact-window-titlebar-height, 44px);
		--_titlebar-safe-top: env(safe-area-inset-top);
		--_titlebar-action-size: 32px;
		--_titlebar-action-circle: 32px;
		--_titlebar-action-icon: 16px;
		--ui-button-height: 32px;
		background: var(
			--ui-window-header,
			light-dark(
				color-mix(in srgb, var(--ui-primary) 3.5%, #faf9fd),
				color-mix(in srgb, var(--ui-primary) 6%, #1c1926)
			)
		);
		border-bottom: 1px solid color-mix(in srgb, var(--ui-border) 32%, transparent);
		padding-left: max(14px, env(safe-area-inset-left));
		padding-right: max(10px, env(safe-area-inset-right));
	}
	.is-compact .application-window__identity {
		gap: 8px;
		font-size: 14px;
		font-weight: 630;
	}
	.is-compact .application-window__identity > svg {
		padding: 5px;
		border-radius: 9px;
	}
	/* 窄屏/移动端顶栏操作按钮保持与桌面端一致的轻盈无框图标钮，去重边框胶囊负担 */
	.is-compact .application-window__controls {
		gap: 4px;
	}
	.is-compact .application-window__controls > [data-ui='button'][data-ui-icon-only] {
		--_titlebar-action-inset: 0px;
		inline-size: 32px;
		block-size: 32px;
		border-width: 0;
		--ui-button-radius: 999px;
		--ui-button-background: transparent;
		--ui-button-text: color-mix(in srgb, var(--ui-text) 72%, var(--ui-muted));
	}
	.is-compact .application-window__titlebar:has(.window-tabs) {
		--_titlebar-height: var(--ui-compact-window-titlebar-height, 42px);
		--_window-tab-close-height: 26px;
		--_window-tab-top-inset: 4px;
		gap: 4px;
		background: color-mix(in srgb, var(--ui-window-header, var(--ui-background)) 88%, var(--ui-text) 5%);
		border-bottom: 0;
		padding-inline: max(4px, env(safe-area-inset-left)) max(8px, env(safe-area-inset-right));
	}
	.is-compact .application-window__titlebar :deep(.window-actions) {
		max-width: 34%;
		overflow-x: auto;
		scrollbar-width: none;
		overscroll-behavior-x: contain;
	}
	.is-compact .application-window__body {
		padding: 0 env(safe-area-inset-right) env(safe-area-inset-bottom) env(safe-area-inset-left);
	}
</style>
