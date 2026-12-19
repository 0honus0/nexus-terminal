<script setup lang="ts">
	import { GridStack, type GridItemHTMLElement } from 'gridstack';
	import 'gridstack/dist/gridstack.min.css';
	import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue';
	import type { DesktopPage, DesktopTile } from './desktop-api.js';

	const { page, columns, rows, cellHeight, margin, editing, dropOnPage } = defineProps<{
		page: DesktopPage;
		columns: number;
		rows: number;
		cellHeight: number;
		margin: number;
		editing: boolean;
		dropOnPage: (source: DesktopPage, key: string, point: Pick<MouseEvent, 'clientX' | 'clientY'>) => boolean;
	}>();
	const emit = defineEmits<{
		layout: [source: DesktopPage, tiles: DesktopTile[]];
		drag: [source: DesktopPage, start?: { tile: HTMLElement; point: Pick<MouseEvent, 'clientX' | 'clientY'> }];
	}>();
	const root = ref<HTMLElement>();
	const pageRows = computed(() => (editing ? rows : Math.max(1, ...page.tiles.map((tile) => tile.y + tile.h))));
	let grid: GridStack | undefined;

	function applyOptions(): void {
		if (!grid) return;
		const minRow = pageRows.value;
		if (
			grid.opts.cellHeight === cellHeight &&
			grid.opts.margin === margin &&
			grid.opts.minRow === minRow &&
			grid.opts.maxRow === rows
		)
			return;
		grid.updateOptions({ cellHeight, margin, minRow, maxRow: rows });
	}

	function sync(): void {
		if (!grid || !root.value) return;
		applyOptions();
		const tiles = new Map(page.tiles.map((tile) => [tile.key, tile]));
		grid.batchUpdate();
		try {
			for (const node of [...grid.engine.nodes])
				if (node.el && !tiles.has(node.id!)) grid.removeWidget(node.el, false);
			for (const element of root.value.querySelectorAll<GridItemHTMLElement>(':scope > .grid-stack-item')) {
				const tile = tiles.get(element.dataset.tile!);
				if (!tile) continue;
				const node = element.gridstackNode;
				if (
					node?.id === tile.key &&
					node.x === tile.x &&
					node.y === tile.y &&
					node.w === tile.w &&
					node.h === tile.h
				)
					continue;
				const position = { id: tile.key, x: tile.x, y: tile.y, w: tile.w, h: tile.h };
				if (node) grid.update(element, position);
				else grid.makeWidget(element, position);
			}
		} finally {
			grid.batchUpdate(false);
		}
	}

	function commit(): void {
		if (!grid || !editing) return;
		const nodes = new Map(grid.engine.nodes.map((node) => [node.id, node]));
		emit(
			'layout',
			page,
			page.tiles.map((tile) => {
				const node = nodes.get(tile.key);
				return node ? { ...tile, x: node.x!, y: node.y!, w: node.w!, h: node.h! } : tile;
			}),
		);
	}

	function nudge(event: KeyboardEvent, tile: DesktopTile): void {
		const offsets = new Map([
			['ArrowLeft', [-1, 0]],
			['ArrowRight', [1, 0]],
			['ArrowUp', [0, -1]],
			['ArrowDown', [0, 1]],
		]);
		const direction = offsets.get(event.key);
		const element = grid?.engine.nodes.find((node) => node.id === tile.key)?.el;
		if (!editing || !direction || !element) return;
		event.preventDefault();
		grid?.update(
			element,
			event.shiftKey
				? { w: Math.max(1, tile.w + direction[0]!), h: Math.max(1, tile.h + direction[1]!) }
				: { x: Math.max(0, tile.x + direction[0]!), y: Math.max(0, tile.y + direction[1]!) },
		);
		commit();
	}

	onMounted(() => {
		if (!root.value) return;
		grid =
			GridStack.init(
				{
					column: columns,
					auto: false,
					mode: 'float',
					animate: false,
					staticGrid: !editing,
					cellHeight,
					margin,
					minRow: pageRows.value,
					maxRow: rows,
					draggable: { handle: '.desktop-tile__move' },
					resizable: { handles: 'se', element: '.desktop-tile__resize' },
				},
				root.value,
			) ?? undefined;
		grid?.on('dragstart', (event, tile) => emit('drag', page, { tile, point: event as MouseEvent }));
		grid?.on('dragstop', (event, tile) => {
			const key = tile.dataset.tile;
			const dropped = editing && key && dropOnPage(page, key, event as MouseEvent);
			emit('drag', page);
			if (dropped) void nextTick(sync);
			else commit();
		});
		grid?.on('resizestop', commit);
		sync();
	});

	watch(() => page.tiles, sync, { flush: 'post' });
	watch([pageRows, () => cellHeight, () => margin, () => rows], applyOptions, { flush: 'post' });
	watch(
		() => editing,
		(value) => grid?.setStatic(!value),
		{ flush: 'post' },
	);
	onBeforeUnmount(() => {
		grid?.off('dragstart dragstop resizestop');
		grid?.destroy(false);
		grid = undefined;
		emit('drag', page);
	});
</script>

<template>
	<div class="desktop-canvas">
		<div
			ref="root"
			class="grid-stack desktop-grid"
			:data-editing="editing || undefined"
			:style="{ marginInline: `-${margin}px` }"
		>
			<div v-for="tile in page.tiles" :key="tile.key" class="grid-stack-item" :data-tile="tile.key">
				<div
					class="grid-stack-item-content"
					:data-single-tile="(tile.w === 1 && tile.h === 1) || undefined"
					@keydown.self="nudge($event, tile)"
				>
					<slot :tile="tile" :nudge="(event: KeyboardEvent) => nudge(event, tile)" />
				</div>
			</div>
		</div>
	</div>
</template>

<style scoped>
	.desktop-canvas {
		position: relative;
		touch-action: pan-y;
		flex: 1;
		min-height: 0;
		overflow: clip;
	}
	.desktop-grid {
		isolation: isolate;
		min-height: 0;
	}
	.grid-stack-item-content {
		display: flex;
		min-width: 0;
		min-height: 0;
		border-radius: var(--ui-tile-radius, 22px);
		overflow: hidden;
		contain: layout style;
		transition: transform calc(160ms * var(--ui-motion-factor, 1) / var(--ui-motion-speed, 1))
			cubic-bezier(0.22, 1, 0.36, 1);
	}
	.desktop-grid:not([data-editing]) .grid-stack-item-content[data-single-tile] {
		overflow: visible;
	}
	.grid-stack-item-content:not([data-single-tile]) {
		box-shadow: var(--ui-tile-shadow);
	}
	@media (hover: hover) {
		.desktop-grid:not([data-editing]) .grid-stack-item-content:not([data-single-tile]):hover {
			transform: translate3d(0, -2px, 0);
		}
	}
	.desktop-grid:not([data-editing]) .grid-stack-item-content:not([data-single-tile]):active {
		transform: scale3d(0.986, 0.986, 1);
	}
</style>
