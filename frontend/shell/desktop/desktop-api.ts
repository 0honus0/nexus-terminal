import { onScopeDispose, shallowRef } from 'vue';
import { v4 as uuid } from 'uuid';
import jsonPatch from 'fast-json-patch';
import {
	validatePages,
	type DesktopLayoutSnapshot,
	type DesktopLayout,
	type DesktopPage,
	type DesktopTile,
	type DesktopProfile,
} from '../layout/desktop-layout-types.js';
import { desktopRows, LayoutProfiles } from '../layout/layout-api.js';
import { LayoutProfileSchema, type LayoutProfile } from '../../platform/viewport/viewport-api.js';
import type { LogApi } from '../../platform/log/log-api.js';

import { mergeDesktopLayout } from './desktop-layout-save.js';
import { findDesktopPosition } from './desktop-grid-layout.js';

export { computeDesktopGridMetrics, paginateDesktopPages } from './desktop-grid-layout.js';

export { default as DesktopShell } from './DesktopShell.vue';

export { default as DesktopTileCover } from './DesktopTileCover.vue';

export type { DesktopPage, DesktopTile, DesktopProfile } from '../layout/desktop-layout-types.js';

export interface DesktopPreferencesApi {
	readonly pins: { readonly value: readonly string[] };
	setPins(keys: string[], pinned: boolean): void;
	readLayout(): Promise<DesktopLayoutSnapshot>;
	saveLayout(input: DesktopLayoutSnapshot): Promise<{ conflict: boolean; snapshot: DesktopLayoutSnapshot }>;
}

interface LayoutSave {
	before: DesktopLayout;
	rollback?: DesktopLayout;
}

export interface DesktopTileProps {
	readonly size: { readonly columns: number; readonly rows: number };
	open(): void;
}

function emptyLayout(): DesktopLayout {
	const empty = () => ({ pages: [{ id: 'home', tiles: [] }], hidden: [], current: 'home' });

	return { compact: empty(), medium: empty(), wide: empty() };
}

export class DesktopApi {
	readonly rows = desktopRows;
	readonly #layout = shallowRef(emptyLayout());
	readonly #preferences: DesktopPreferencesApi;
	#saved: DesktopLayoutSnapshot | null;
	#saving = false;
	#pending?: LayoutSave;
	#disposed = false;
	readonly #report;
	readonly pins;

	constructor(
		log: Pick<LogApi, 'report'>,
		preferences: DesktopPreferencesApi,
		initial: DesktopLayoutSnapshot | null,
	) {
		this.#report = (code: string, userVisible = false) =>
			log.report({ source: 'desktop', code, level: 'warn', userVisible });
		onScopeDispose(() => {
			this.#disposed = true;
		});
		this.#preferences = preferences;
		this.pins = preferences.pins;
		this.#saved = initial;
		if (initial?.layout) this.#layout.value = initial.layout;
		if (!initial) this.#report('DESKTOP_STORAGE_UNAVAILABLE', true);
	}

	get hasSavedLayout(): boolean {
		return !!this.#saved?.layout;
	}

	get(profile: LayoutProfile) {
		return this.#layout.value[profile];
	}

	page(profile: LayoutProfile): DesktopPage {
		const { pages, current } = this.get(profile);
		return pages.find(({ id }) => id === current) ?? pages[0]!;
	}

	ensure(profile: LayoutProfile, tiles: readonly Omit<DesktopTile, 'x' | 'y'>[]): void {
		for (const tile of tiles) this.add(profile, tile, false);
	}

	add(profile: LayoutProfile, tile: Omit<DesktopTile, 'x' | 'y'>, explicit = true): void {
		const layout = this.get(profile);
		if (
			(!explicit && layout.hidden.includes(tile.key)) ||
			layout.pages.some(({ tiles }) => tiles.some(({ key }) => key === tile.key))
		)
			return;
		const columns = LayoutProfiles[profile].columns;
		const size = { key: tile.key, w: Math.min(tile.w, columns), h: Math.min(tile.h, desktopRows) };
		const preferred = this.page(profile);
		for (const page of [preferred, ...layout.pages.filter((item) => item !== preferred)]) {
			const position = findDesktopPosition(page.tiles, size, columns);
			if (!position) continue;
			this.#set(
				profile,
				{
					...layout,
					current: explicit ? page.id : layout.current,
					hidden: layout.hidden.filter((key) => key !== tile.key),
					pages: layout.pages.map((item) =>
						item === page ? { ...item, tiles: [...item.tiles, { ...size, ...position }] } : item,
					),
				},
				explicit,
			);
			return;
		}
		const id = uuid();
		this.#set(
			profile,
			{
				...layout,
				current: explicit ? id : layout.current,
				hidden: layout.hidden.filter((key) => key !== tile.key),
				pages: [...layout.pages, { id, tiles: [{ ...size, x: 0, y: 0 }] }],
			},
			explicit,
		);
	}

	isTileVisible(key: string): boolean {
		return LayoutProfileSchema.options.some((profile) =>
			this.get(profile).pages.some(({ tiles }) => tiles.some((tile) => tile.key === key)),
		);
	}

	setTileVisible(key: string, visible: boolean): void {
		for (const profile of LayoutProfileSchema.options) {
			if (visible) {
				const current = this.page(profile).id;
				this.add(profile, { key, w: 1, h: 1 });
				this.selectPage(profile, current);
			} else this.remove(profile, key);
		}
	}

	setTiles(profile: LayoutProfile, pageId: string, tiles: DesktopTile[]): void {
		const layout = this.get(profile);
		const pages = layout.pages.map((page) => (page.id === pageId ? { ...page, tiles } : page));
		if (validatePages(pages, LayoutProfiles[profile].columns)) this.#set(profile, { ...layout, pages });
	}

	remove(profile: LayoutProfile, key: string): void {
		const layout = this.get(profile);
		this.#set(profile, {
			...layout,
			hidden: [...new Set([...layout.hidden, key])],
			pages: layout.pages.map((page) => ({ ...page, tiles: page.tiles.filter((tile) => tile.key !== key) })),
		});
	}

	pruneTiles(exclusion: (key: string) => 'disabled' | 'uninstalled' | undefined): void {
		const keepPreference = (key: string) => exclusion(key) !== 'uninstalled';

		for (const profile of LayoutProfileSchema.options) {
			const layout = this.get(profile);
			const hidden = layout.hidden.filter(keepPreference);
			const pages = layout.pages.map((page) => {
				const tiles = page.tiles.filter(({ key }) => exclusion(key) === undefined);
				return tiles.length === page.tiles.length ? page : { ...page, tiles };
			});
			if (hidden.length !== layout.hidden.length || pages.some((page, index) => page !== layout.pages[index]))
				this.#set(profile, { ...layout, pages, hidden }, false);
		}

		const removed = this.pins.value.filter((key) => !keepPreference(key));
		if (removed.length) this.#preferences.setPins(removed, false);
	}

	selectPage(profile: LayoutProfile, id: string): void {
		const layout = this.get(profile);
		if (layout.current !== id && layout.pages.some((page) => page.id === id))
			this.#set(profile, { ...layout, current: id }, false);
	}

	addPage(profile: LayoutProfile): void {
		const layout = this.get(profile);
		const id = uuid();
		this.#set(profile, { ...layout, current: id, pages: [...layout.pages, { id, tiles: [] }] });
	}

	moveTile(
		profile: LayoutProfile,
		key: string,
		destination: string,
		preferred?: Pick<DesktopTile, 'x' | 'y'>,
	): boolean {
		const layout = this.get(profile);
		const source = layout.pages.find((page) => page.tiles.some((tile) => tile.key === key));
		const target = layout.pages.find((page) => page.id === destination);
		const tile = source?.tiles.find((item) => item.key === key);
		if (!tile || !target || source === target) return false;
		const position = findDesktopPosition(target.tiles, tile, LayoutProfiles[profile].columns, this.rows, preferred);
		if (!position) {
			this.#report('DESKTOP_PAGE_FULL', true);
			return false;
		}
		const pages = layout.pages.map((page) => {
			if (page === source) return { ...page, tiles: page.tiles.filter((item) => item !== tile) };
			if (page === target) return { ...page, tiles: [...page.tiles, { ...tile, ...position }] };
			return page;
		});
		this.#set(profile, { ...layout, pages });
		return true;
	}

	removePage(profile: LayoutProfile, id: string): void {
		const layout = this.get(profile);
		const removed = layout.pages.find((page) => page.id === id);
		if (!removed || layout.pages.length <= 1) return;
		const remaining = layout.pages
			.filter((page) => page !== removed)
			.map((page) => ({ ...page, tiles: [...page.tiles] }));
		if (!remaining.length) return;
		const columns = LayoutProfiles[profile].columns;
		for (const tile of [...removed.tiles].sort((a, b) => b.w * b.h - a.w * a.h)) {
			let placed = false;
			for (const page of remaining) {
				const position = findDesktopPosition(page.tiles, tile, columns);
				if (!position) continue;
				page.tiles.push({ ...tile, ...position });
				placed = true;
				break;
			}
			if (!placed) {
				this.#report('DESKTOP_PAGE_FULL', true);
				return;
			}
		}
		this.#set(profile, {
			...layout,
			current: id === this.page(profile).id ? remaining[0]!.id : layout.current,
			pages: remaining,
		});
	}

	setPinned(key: string, pinned: boolean): void {
		this.#preferences.setPins([key], pinned);
	}

	#set(profile: LayoutProfile, value: DesktopProfile, explicit = true): void {
		const before = this.#layout.value;
		this.#layout.value = { ...before, [profile]: value };
		// 批量排布只提交一次。首读失败时不以自动生成的默认布局覆盖远端。
		if (!this.#saved && !explicit && !this.#pending) return;
		if (this.#pending) {
			if (explicit) this.#pending.rollback ??= before;
			return;
		}
		this.#pending = { before, rollback: explicit ? before : undefined };
		if (!this.#saving) queueMicrotask(() => void this.#flush());
	}

	async #flush(): Promise<void> {
		if (this.#saving || this.#disposed) return;
		this.#saving = true;
		try {
			while (this.#pending && !this.#disposed) {
				const batch = this.#pending;
				this.#pending = undefined;
				const edited = this.#layout.value;
				try {
					const { view, conflict } = await this.#commit(batch.before, edited);
					if (this.#disposed) return;
					this.#reconcile(edited, view);
					if (conflict && batch.rollback) this.#report('DESKTOP_LAYOUT_CONFLICT', true);
				} catch {
					if (this.#disposed) return;
					if (batch.rollback) this.#reconcile(edited, batch.rollback);
					this.#report('DESKTOP_STORAGE_UNAVAILABLE', !!batch.rollback);
				}
			}
		} finally {
			this.#saving = false;
		}
	}

	// 请求期间产生的编辑以旧视图为基准。先合入回执或回滚结果，再提交下一批。
	#reconcile(edited: DesktopLayout, view: DesktopLayout): void {
		const pending = this.#pending;
		if (!pending) {
			this.#layout.value = view;
			return;
		}
		const { result, conflict } = mergeDesktopLayout(edited, this.#layout.value, view);
		if (conflict && pending.rollback) this.#report('DESKTOP_LAYOUT_CONFLICT', true);
		pending.before = view;
		if (pending.rollback) pending.rollback = mergeDesktopLayout(edited, pending.rollback, view).result;
		this.#layout.value = result;
	}

	async #commit(before: DesktopLayout, edited: DesktopLayout) {
		let saved = this.#saved ?? (await this.#preferences.readLayout());
		for (let attempt = 0; ; attempt++) {
			if (this.#disposed) throw new Error('DESKTOP_STORAGE_UNAVAILABLE');
			const current = saved.layout ?? emptyLayout();
			const { result, view, conflict } = mergeDesktopLayout(saved.layout ? before : current, edited, current);
			if (!jsonPatch.compare(current, result).length) {
				this.#saved = saved;
				return { view, conflict };
			}
			if (attempt === 4) {
				// 竞争持续时只恢复本轮改过的分档，其他分档仍等下次加载。
				for (const profile of LayoutProfileSchema.options)
					if (edited[profile] !== before[profile]) view[profile] = current[profile];
				return { view, conflict: true };
			}
			try {
				const next = await this.#preferences.saveLayout({ revision: saved.revision, layout: result });
				this.#saved = saved = next.snapshot;
				if (!next.conflict) return { view, conflict };
			} catch (error) {
				// 响应丢失时只回读核实。只有显式的版本冲突才允许重新合并提交。
				if (this.#disposed) throw error;
				const latest = await this.#preferences.readLayout();
				this.#saved = latest;
				if (latest.layout) {
					// 只核对本次写入的差异，回读前其他设备可能已继续编辑。
					const check = mergeDesktopLayout(current, result, latest.layout);
					if (!check.conflict && !jsonPatch.compare(latest.layout, check.result).length)
						return { view, conflict };
				}
				throw error;
			}
		}
	}
}
