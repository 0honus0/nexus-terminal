import rcompare from 'semver/functions/rcompare.js';
import gt from 'semver/functions/gt.js';
import prerelease from 'semver/functions/prerelease.js';
import valid from 'semver/functions/valid.js';
import type { UiBadgeProps } from '../../ui/ui-component-types.js';
import type { PluginManifest } from '../../plugin/runtime/plugin-manifest-types.js';
import type {
	PluginReadiness,
	PluginRuntimeInfo,
	PluginRuntimeIssue,
} from '../../plugin/runtime/plugin-state-types.js';
import type { MarketplacePlugin } from './marketplace-types.js';
import type { MarketplaceCatalogPlugin } from './marketplace-catalog-types.js';

function parseLocale(value: string): Intl.Locale | undefined {
	try {
		return new Intl.Locale(value);
	} catch {
		return undefined;
	}
}

function localizedText(
	locale: string,
	entries: readonly (readonly [string, string | undefined])[],
): string | undefined {
	const language = parseLocale(locale);
	if (!language) return;

	const translations = new Map(entries.map(([tag, text]) => [parseLocale(tag)?.baseName, text?.trim()]));
	let tag = language.baseName;
	while (tag) {
		const text = translations.get(tag);
		if (text) return text;
		const parent = tag.lastIndexOf('-');
		tag = parent < 0 ? '' : tag.slice(0, parent);
	}

	// 只有语言或文字系统时，使用 Intl 推导区域，例如 zh 对应 zh-CN。
	if (!language.region) {
		const preferred = language.maximize().baseName;
		for (const [candidate, text] of translations) {
			if (text && candidate && parseLocale(candidate)?.maximize().baseName === preferred) return text;
		}
	}
}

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
		marketplaceLabel(pack.name)
	);
}

export function marketplaceInstalledDescription(
	item: Pick<MarketplacePlugin, 'description' | 'localizedDescriptions'>,
	locale: string,
): string | undefined {
	return (
		localizedText(locale, Object.entries(item.localizedDescriptions ?? {})) ??
		(item.description?.trim() || undefined)
	);
}

export function marketplaceInstalledName(
	item: Pick<MarketplacePlugin, 'pluginId' | 'displayName' | 'localizedNames'>,
	locale: string,
	contribution?: string,
): string {
	return (
		localizedText(locale, Object.entries(item.localizedNames ?? {})) ??
		item.displayName ??
		(item.localizedNames ? undefined : contribution) ??
		marketplaceLabel(item.pluginId)
	);
}

export function marketplaceLabel(id: string): string {
	return id
		.split('/')
		.at(-1)!
		.split('-')
		.map((word) => word.charAt(0).toUpperCase() + word.slice(1))
		.join(' ');
}

const marketplaceFallbackAccents: Readonly<Record<string, string>> = {
	server: 'var(--ui-app-indigo)',
	'square-terminal': 'var(--ui-app-violet)',
	terminal: 'var(--ui-app-steel)',
	wrench: 'var(--ui-app-cyan)',
};

export function marketplacePluginAccent(
	icon?: string,
	kind?: MarketplacePlugin['kind'],
	resolvedColor?: string,
): string {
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

export function isMarketplaceUpdate(item: MarketplacePlugin, candidate: MarketplaceCatalogPlugin['versions'][number]) {
	return (
		item.source.kind === 'repository' &&
		item.source.repositoryId === candidate.repositoryId &&
		item.pluginId === candidate.package.name &&
		!!valid(item.version) &&
		gt(candidate.package.version, item.version) &&
		(!!prerelease(item.version) || !prerelease(candidate.package.version))
	);
}

export type MarketplaceInstalledStatus =
	'available' | 'starting' | 'stopping' | 'configuration' | 'blocked' | 'disabled' | 'unavailable' | 'failed';

export const marketplaceStatusTones = {
	available: 'success',
	starting: 'primary',
	stopping: 'primary',
	configuration: 'warning',
	blocked: 'warning',
	disabled: 'neutral',
	unavailable: 'warning',
	failed: 'danger',
} satisfies Record<MarketplaceInstalledStatus, UiBadgeProps['tone']>;

export function marketplaceInstalledPresentation<T extends { id: string; readiness: PluginReadiness }>(
	item: MarketplacePlugin,
	live: PluginRuntimeInfo | undefined,
	entries: readonly T[],
	blocked = false,
): { status: MarketplaceInstalledStatus; configuration?: T } {
	if (blocked || item.blocked) return { status: 'blocked' };
	const runtime = live?.version === item.version ? live : item.runtime;
	const status = marketplaceInstalledStatus({ ...item, runtime });
	if (status !== 'available' && status !== 'configuration') return { status };

	// 同一插件的应用共享前端就绪状态。优先定位后端指定的配置入口。
	const frontend = entries[0]?.readiness;
	const reason =
		(runtime?.readiness.state === 'pending' ? runtime.readiness.reason : undefined) ??
		(frontend?.state === 'pending' ? frontend.reason : undefined);
	if (!reason) return { status };
	const configuration = reason.applicationId
		? entries.find(({ id }) => id === reason.applicationId)
		: entries.length === 1
			? entries[0]
			: undefined;
	return { status: 'configuration', configuration };
}

const dependencyIssues = {
	PLUGIN_DEPENDENCY_NOT_RUNNING: true,
	PLUGIN_DEPENDENCY_NOT_READY: true,
	PLUGIN_DEPENDENCY_VERSION_MISMATCH: true,
	PLUGIN_DEPENDENCY_CYCLE: true,
	PLUGIN_DEPENDENCY_SETUP_FAILED: true,
	PLUGIN_START_FAILED: false,
	PLUGIN_STOP_FAILED: false,
} satisfies Record<PluginRuntimeIssue['code'], boolean>;

function marketplaceInstalledStatus({
	enabled,
	hasBackend,
	issue,
	runtime,
}: MarketplacePlugin): MarketplaceInstalledStatus {
	if (runtime?.runtime === 'stopping') return 'stopping';
	if (!enabled) return 'disabled';
	if (issue || runtime?.runtime === 'failed') return 'failed';
	if (runtime?.issues.some(({ code }) => dependencyIssues[code])) return 'blocked';
	if (runtime?.runtime === 'running') {
		if (runtime.readiness.state === 'ready') return 'available';
		return runtime.readiness.reason ? 'configuration' : 'starting';
	}
	if (runtime?.runtime === 'starting') return 'starting';
	if (hasBackend === false) return 'available';
	return 'unavailable';
}
