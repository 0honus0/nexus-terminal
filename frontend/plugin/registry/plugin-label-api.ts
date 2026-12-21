import type { InstalledPlugin } from './registry-types.js';

function parseLocale(value: string): Intl.Locale | undefined {
	try {
		return new Intl.Locale(value);
	} catch {
		return undefined;
	}
}

export function localizedText(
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

export function installedPluginName(
	item: Pick<InstalledPlugin, 'pluginId' | 'displayName' | 'localizedNames'>,
	locale: string,
	contribution?: string,
): string {
	return (
		localizedText(locale, Object.entries(item.localizedNames ?? {})) ??
		item.displayName ??
		(item.localizedNames ? undefined : contribution) ??
		pluginLabel(item.pluginId)
	);
}

export function pluginLabel(id: string): string {
	return id
		.split('/')
		.at(-1)!
		.split('-')
		.map((word) => word.charAt(0).toUpperCase() + word.slice(1))
		.join(' ');
}
