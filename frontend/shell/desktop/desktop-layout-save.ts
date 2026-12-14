import type { DesktopPage, DesktopProfile, DesktopTile } from './desktop-api.js';

export const desktopLayoutKey = 'nexus.desktop.pages';

/** 同一来源、所有分档共用一个存储键。读、合并、写必须都在同一个独占回调内。 */
export async function withDesktopLock(commit: () => void): Promise<void> {
	if (navigator.locks) return navigator.locks.request(desktopLayoutKey, commit);

	// 非安全上下文没有 Web Locks。读写事务串行访问同一个空对象仓库，不另存布局副本。
	return new Promise<void>((resolve, reject) => {
		const request = indexedDB.open(desktopLayoutKey, 1);
		request.onupgradeneeded = () => request.result.createObjectStore('guard');
		request.onerror = () => reject(request.error);
		request.onsuccess = () => {
			const db = request.result;
			try {
				const transaction = db.transaction('guard', 'readwrite');
				transaction.onabort = () => reject(transaction.error);
				transaction.objectStore('guard').get(0).onsuccess = () => {
					try {
						commit();
						resolve();
					} catch (error) {
						reject(error);
					}
				};
			} catch (error) {
				reject(error);
			} finally {
				db.close();
			}
		};
	});
}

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
export function mergeDesktopProfile(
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
		if (previousIds.delete(id)) continue;
		if (pages.has(id)) return;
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
