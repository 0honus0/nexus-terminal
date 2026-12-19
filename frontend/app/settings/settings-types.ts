import { z } from 'zod';

export const AnimationSpeedSchema = z.number().min(0.5).max(2);

export const DesktopWallpaperSchema = z.enum(['silk', 'grid', 'dunes', 'minimal']);

export const DesktopStyleSchema = z.enum(['pastel', 'glass', 'ceramic', 'cream']);

export const DefaultDesktopStyle = 'pastel';

export const DockPinsSchema = z
	.array(z.string().min(1).max(2048))
	.max(1024)
	.refine((keys) => new Set(keys).size === keys.length);

export const TitlebarSizeSchema = z.enum(['compact', 'standard', 'comfortable']);

export const DefaultTitlebarSize = 'standard';

export const WindowTitlebarHeights = { compact: 36, standard: 44, comfortable: 52 } as const;

export const CompactWindowTitlebarHeights = { compact: 44, standard: 48, comfortable: 52 } as const;

export const DefaultWindowThemeColor = '#343a40';

export const SettingsPreferencesSchema = z.strictObject({
	locale: z.enum(['en', 'zh']),
	theme: z.enum(['system', 'light', 'dark']),
	themeId: z.string().max(512),
	wallpaper: DesktopWallpaperSchema,
	// 未选择风格时使用界面默认值。
	desktopStyle: DesktopStyleSchema.optional(),
	dockPins: DockPinsSchema.optional(),
	motionEffects: z.boolean(),
	animationSpeed: AnimationSpeedSchema,
	escapeAction: z.enum(['minimize', 'close']),
	windowTitlebarSize: TitlebarSizeSchema,
	dialogTitlebarSize: TitlebarSizeSchema,
	windowThemeColor: z
		.string()
		.regex(/^#[0-9a-f]{6}$/iu)
		.nullable(),
});

export type SettingsPreferences = z.infer<typeof SettingsPreferencesSchema>;

export const SettingsPatchSchema = SettingsPreferencesSchema.omit({ dockPins: true }).partial();

export const SettingsSnapshotSchema = z.strictObject({
	preferences: SettingsPreferencesSchema,
	revision: z.int().nonnegative(),
});

export type SettingsSnapshot = z.infer<typeof SettingsSnapshotSchema>;

export const defaultSettings: SettingsPreferences = Object.freeze({
	locale: 'en',
	theme: 'system',
	themeId: '',
	wallpaper: 'silk',
	motionEffects: true,
	animationSpeed: 1.2,
	escapeAction: 'minimize',
	windowTitlebarSize: DefaultTitlebarSize,
	dialogTitlebarSize: DefaultTitlebarSize,
	windowThemeColor: null,
});

export const SettingsPluginId = '@nexus-terminal/settings';

export const SettingsTopic = { pluginId: SettingsPluginId, name: 'preferences' } as const;
