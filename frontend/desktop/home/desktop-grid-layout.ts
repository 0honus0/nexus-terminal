import { GridStackEngine, Utils, type GridStackNode } from 'gridstack';
import { desktopRows, LayoutProfiles } from '../../system/layout/desktop-grid-api.js';
import { type LayoutProfile } from '../../infra/viewport/viewport-api.js';
import type { DesktopPage, DesktopTile } from '../../system/layout/desktop-layout-types.js';

interface DesktopGridMetrics {
	readonly cellHeight: number;
	readonly margin: number;
	readonly visibleRows: number;
}

export interface DesktopDisplayPage {
	readonly key: string;
	readonly pageId: string;
	readonly sliceIndex: number;
	readonly page: DesktopPage;
}

export function findDesktopPosition(
	tiles: readonly DesktopTile[],
	size: Pick<DesktopTile, 'w' | 'h'>,
	columns: number,
	maxRows = desktopRows,
	preferred?: Pick<DesktopTile, 'x' | 'y'>,
) {
	if (size.w > columns || size.h > maxRows) return;
	if (preferred) {
		const maxX = columns - size.w;
		const maxY = maxRows - size.h;
		const wantedX = Math.min(maxX, Math.max(0, preferred.x));
		const wantedY = Math.min(maxY, Math.max(0, preferred.y));
		let nearest: Pick<DesktopTile, 'x' | 'y'> | undefined;
		let distance = Infinity;
		for (let y = 0; y <= maxY; y++) {
			for (let x = 0; x <= maxX; x++) {
				const candidateDistance = (x - wantedX) ** 2 + (y - wantedY) ** 2;
				const area = { x, y, w: size.w, h: size.h };
				if (candidateDistance >= distance || tiles.some((tile) => Utils.isIntercepted(tile, area))) continue;
				nearest = { x, y };
				distance = candidateDistance;
			}
		}
		return nearest;
	}
	const engine = new GridStackEngine({ column: columns, nodes: tiles.map((tile) => ({ ...tile })) });
	const candidate: GridStackNode = { ...size };
	if (!engine.findEmptyPosition(candidate) || candidate.x === undefined || candidate.y === undefined) return;
	if (candidate.y + size.h <= maxRows) return { x: candidate.x, y: candidate.y };
}

/** 在可读高度范围内优先容纳更多整行，行高以当前分档的列宽为基准。 */
export function computeDesktopGridMetrics(
	profile: LayoutProfile,
	availableWidth: number,
	availableHeight: number,
	maxRows = desktopRows,
): DesktopGridMetrics {
	const config = LayoutProfiles[profile];
	const colPitch =
		availableWidth > 0
			? (availableWidth + config.margin * 2) / config.columns
			: config.minContentHeight + config.margin * 2;
	const contentWidth = Math.max(1, colPitch - config.margin * 2);
	const targetContentHeight = Math.round(
		Math.min(config.maxContentHeight, Math.max(config.minContentHeight, contentWidth * config.aspect)),
	);
	const targetCellHeight = targetContentHeight + config.margin * 2;
	if (availableHeight <= 0) return { cellHeight: targetCellHeight, margin: config.margin, visibleRows: maxRows };
	const minimumCellHeight = config.minContentHeight + config.margin * 2;
	const visibleRows = Math.min(maxRows, Math.floor(availableHeight / minimumCellHeight));
	if (visibleRows >= 1) {
		return {
			cellHeight: Math.min(targetCellHeight, Math.floor(availableHeight / visibleRows)),
			margin: config.margin,
			visibleRows,
		};
	}
	const cellHeight = Math.max(48, Math.floor(availableHeight));
	return {
		cellHeight,
		margin: Math.min(config.margin, Math.max(2, Math.floor(cellHeight / 14))),
		visibleRows: 1,
	};
}

/** 视口高度不足时对页面做无损虚拟溢出分页与临时限高，不修改持久化布局数据。 */
export function paginateDesktopPages(
	pages: readonly DesktopPage[],
	columns: number,
	visibleRows: number,
): readonly DesktopDisplayPage[] {
	const limit = Math.max(1, visibleRows);
	const result: DesktopDisplayPage[] = [];
	for (const page of pages) {
		if (!page.tiles.length || page.tiles.every((tile) => tile.y + tile.h <= limit)) {
			result.push({ key: page.id, pageId: page.id, sliceIndex: 0, page });
			continue;
		}
		const first: DesktopTile[] = [];
		const overflow: DesktopTile[] = [];
		for (const tile of page.tiles) {
			if (tile.y + tile.h <= limit) first.push(tile);
			else if (tile.y === 0) first.push({ ...tile, h: limit });
			else overflow.push({ ...tile, h: Math.min(tile.h, limit) });
		}
		overflow.sort((a, b) => a.y - b.y || a.x - b.x);
		const slices: DesktopTile[][] = first.length ? [first] : [];
		const overflowStart = slices.length;
		for (const tile of overflow) {
			let placed = false;
			for (let index = overflowStart; index < slices.length; index++) {
				const target = slices[index]!;
				const position = findDesktopPosition(target, tile, columns, limit);
				if (!position) continue;
				target.push({ ...tile, ...position });
				placed = true;
				break;
			}
			if (!placed) slices.push([{ ...tile, x: 0, y: 0 }]);
		}
		if (!slices.length) slices.push([]);
		for (const [sliceIndex, tiles] of slices.entries()) {
			const key = sliceIndex === 0 ? page.id : `${page.id}:${sliceIndex}`;
			result.push({ key, pageId: page.id, sliceIndex, page: { id: key, tiles } });
		}
	}
	return result;
}
