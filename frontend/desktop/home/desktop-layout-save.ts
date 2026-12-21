import {
	validatePages,
	type DesktopPage,
	type DesktopProfile,
	type DesktopTile,
	type DesktopLayout,
} from '../../system/layout/desktop-layout-types.js';
import { LayoutProfiles } from '../../system/layout/desktop-grid-api.js';
import { LayoutProfileSchema } from '../../infra/viewport/viewport-api.js';

// 没有此卡片、明确隐藏、放置在某个页面是三个独立状态。
type Placement = { page: string; tile: DesktopTile } | 'hidden' | undefined;

function placements(layout: DesktopProfile): Map<string, Placement> {
	const result = new Map<string, Placement>();
	for (const key of layout.hidden) result.set(key, 'hidden');
	for (const page of layout.pages) for (const tile of page.tiles) result.set(tile.key, { page: page.id, tile });
	return result;
}

function same(left: Placement, right: Placement): boolean {
	if (!left || !right || left === 'hidden' || right === 'hidden') return left === right;
	const a = left.tile,
		b = right.tile;
	return left.page === right.page && a.x === b.x && a.y === b.y && a.w === b.w && a.h === b.h;
}

/** 只携带当前视图实际变动的页面和卡片；冲突时不猜测用户要覆盖哪一个位置。 */
function mergeDesktopProfile(
	before: DesktopProfile,
	edited: DesktopProfile,
	saved: DesktopProfile,
): DesktopProfile | undefined {
	const prior = placements(before);
	const latest = placements(saved);
	if (
		before.pages.length === saved.pages.length &&
		before.pages.every(({ id }, i) => id === saved.pages[i]!.id) &&
		prior.size === latest.size &&
		[...prior].every(([key, value]) => same(value, latest.get(key)))
	)
		return edited;

	const pages = new Map<string, DesktopPage>();
	for (const { id } of saved.pages) pages.set(id, { id, tiles: [] });
	const previousIds = new Set(before.pages.map((page) => page.id));
	for (const { id } of edited.pages) {
		// 新增页面的 UUID 已存在时，回读的快照可能已经包含本次提交。
		if (previousIds.delete(id) || pages.has(id)) continue;
		pages.set(id, { id, tiles: [] });
	}
	for (const id of previousIds) pages.delete(id);
	if (!pages.size) return;

	const next = placements(edited);
	for (const key of new Set([...next.keys(), ...prior.keys()])) {
		const from = prior.get(key),
			to = next.get(key),
			current = latest.get(key);
		if (same(from, to) || same(current, to)) continue;
		if (!same(from, current)) return;
		if (to === undefined) latest.delete(key);
		else latest.set(key, to);
	}
	const hidden: string[] = [];
	for (const [key, value] of latest) {
		if (value === 'hidden') hidden.push(key);
		else if (value) {
			const target = pages.get(value.page);
			if (!target) return;
			target.tiles.push(value.tile);
		}
	}
	const current = pages.has(edited.current) ? edited.current : saved.current;
	return { pages: [...pages.values()], hidden, current: pages.has(current) ? current : pages.keys().next().value! };
}

// 仅合并本次改过的分档。保留本机当前页，只有主动翻页才更新服务端的选择。
export function mergeDesktopLayout(before: DesktopLayout, edited: DesktopLayout, current: DesktopLayout) {
	const result = { ...current };
	const view = { ...edited };
	let conflict = false;
	for (const profile of LayoutProfileSchema.options) {
		if (edited[profile] === before[profile]) continue;
		const merged = mergeDesktopProfile(before[profile], edited[profile], current[profile]);
		if (!merged || !validatePages(merged.pages, LayoutProfiles[profile].columns)) {
			conflict = true;
			view[profile] = current[profile];
			continue;
		}
		const active = current[profile].current;
		const keepSelection =
			edited[profile].current === before[profile].current &&
			merged.current !== active &&
			merged.pages.some((page) => page.id === active);
		result[profile] = keepSelection ? { ...merged, current: active } : merged;
		view[profile] = merged;
	}
	return { result, view, conflict };
}
