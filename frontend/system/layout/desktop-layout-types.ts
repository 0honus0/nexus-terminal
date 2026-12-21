import { z } from 'zod';
import { desktopRows, LayoutProfiles } from './desktop-grid-api.js';
import { LayoutProfileSchema, type LayoutProfile } from '../../infra/viewport/viewport-api.js';

const LayoutKeySchema = z.string().min(1).max(2048);

const TileSchema = z.strictObject({
	key: LayoutKeySchema,
	w: z.int().min(1).max(LayoutProfiles.wide.columns),
	h: z.int().min(1).max(desktopRows),
	x: z.int().nonnegative(),
	y: z.int().nonnegative(),
});

const PageSchema = z.strictObject({ id: LayoutKeySchema, tiles: z.array(TileSchema) });

const ProfileSchema = z.strictObject({
	pages: z.array(PageSchema).min(1),
	hidden: z.array(LayoutKeySchema),
	current: LayoutKeySchema,
});

const DesktopLayoutSchema = z.record(LayoutProfileSchema, ProfileSchema).refine((layout) =>
	LayoutProfileSchema.options.every((profile) => {
		const { pages, hidden, current } = layout[profile];
		const excluded = new Set(hidden);
		return (
			excluded.size === hidden.length &&
			pages.some(({ id }) => id === current) &&
			pages.every((page) => page.tiles.every((tile) => !excluded.has(tile.key))) &&
			validatePages(pages, LayoutProfiles[profile].columns)
		);
	}),
);

export const DesktopLayoutSnapshotSchema = z.strictObject({
	revision: z.int().nonnegative(),
	layout: DesktopLayoutSchema.nullable(),
});

export type DesktopLayoutSnapshot = z.infer<typeof DesktopLayoutSnapshotSchema>;

export type DesktopTile = z.infer<typeof TileSchema>;

export type DesktopPage = z.infer<typeof PageSchema>;

export type DesktopLayout = z.infer<typeof DesktopLayoutSchema>;

export type DesktopProfile = DesktopLayout[LayoutProfile];

export function validatePages(pages: readonly DesktopPage[], columns: number): boolean {
	const keys = new Set<string>();
	const ids = new Set<string>();
	return pages.every(({ id, tiles }) => {
		if (ids.has(id)) return false;
		ids.add(id);
		return tiles.every((tile, index) => {
			if (keys.has(tile.key) || tile.x + tile.w > columns || tile.y + tile.h > desktopRows) return false;
			keys.add(tile.key);
			return !tiles
				.slice(0, index)
				.some(
					(other) =>
						tile.x < other.x + other.w &&
						other.x < tile.x + tile.w &&
						tile.y < other.y + other.h &&
						other.y < tile.y + tile.h,
				);
		});
	});
}
