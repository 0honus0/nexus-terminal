import { localizedText, pluginLabel } from '../../plugin/registry/plugin-label-api.js';
import rcompare from 'semver/functions/rcompare.js';
import gt from 'semver/functions/gt.js';
import prerelease from 'semver/functions/prerelease.js';
import valid from 'semver/functions/valid.js';
import type { UiBadgeProps } from '../../ui/components/ui-component-types.js';
import type { PluginManifest } from '../../plugin/runtime/plugin-manifest-types.js';
import { PluginStatus } from '../../plugin/services/plugin-state-types.js';
import type { InstalledPlugin } from '../../plugin/registry/registry-types.js';
import type { MarketplaceCatalogPlugin } from './marketplace-catalog-types.js';

export function marketplaceDescription(pack: PluginManifest, locale: string): string | undefined {
	return (
		localizedText(
			locale,
			Object.entries(pack.nexus.i18n ?? {}).map(([tag, { description }]) => [tag, description]),
		) ??
		(pack.description?.trim() || undefined)
	);
}

export function marketplacePackageName(pack: PluginManifest, locale: string): string {
	return (
		localizedText(
			locale,
			Object.entries(pack.nexus.i18n ?? {}).map(([tag, { displayName }]) => [tag, displayName]),
		) ??
		pack.displayName ??
		pluginLabel(pack.name)
	);
}

export function marketplaceInstalledDescription(
	item: Pick<InstalledPlugin, 'description' | 'localizedDescriptions'>,
	locale: string,
): string | undefined {
	return (
		localizedText(locale, Object.entries(item.localizedDescriptions ?? {})) ??
		(item.description?.trim() || undefined)
	);
}

const marketplaceFallbackAccents: Readonly<Record<string, string>> = {
	server: 'var(--ui-app-indigo)',
	'square-terminal': 'var(--ui-app-violet)',
	terminal: 'var(--ui-app-steel)',
	wrench: 'var(--ui-app-cyan)',
};

export function marketplacePluginAccent(icon?: string, kind?: InstalledPlugin['kind'], resolvedColor?: string): string {
	return (
		resolvedColor ??
		(icon ? marketplaceFallbackAccents[icon] : undefined) ??
		(kind === 'extension' ? 'var(--ui-app-cyan)' : 'var(--ui-primary)')
	);
}

export function sortMarketplacePlugins(plugins: readonly MarketplaceCatalogPlugin[]): MarketplaceCatalogPlugin[] {
	return plugins.map(({ id, versions }) => ({
		id,
		versions: [...versions].sort((a, b) => rcompare(a.package.version, b.package.version)),
	}));
}

// 发现卡片和详情初始选项共用同一规则，不改变升级检查使用的完整版本顺序。
export function defaultMarketplaceRelease(versions: MarketplaceCatalogPlugin['versions']) {
	return versions.find((entry) => !prerelease(entry.package.version)) ?? versions[0];
}

export function isMarketplaceUpdate(item: InstalledPlugin, candidate: MarketplaceCatalogPlugin['versions'][number]) {
	return (
		item.source.kind === 'repository' &&
		item.source.repositoryId === candidate.repositoryId &&
		item.pluginId === candidate.package.name &&
		!!valid(item.version) &&
		gt(candidate.package.version, item.version) &&
		(!!prerelease(item.version) || !prerelease(candidate.package.version))
	);
}

export const marketplaceStatusTones = {
	[PluginStatus.Available]: 'success',
	[PluginStatus.Starting]: 'primary',
	[PluginStatus.Stopping]: 'primary',
	[PluginStatus.Configuration]: 'warning',
	[PluginStatus.Blocked]: 'warning',
	[PluginStatus.Disabled]: 'neutral',
	[PluginStatus.Unavailable]: 'warning',
	[PluginStatus.Failed]: 'danger',
} satisfies Record<PluginStatus, UiBadgeProps['tone']>;
