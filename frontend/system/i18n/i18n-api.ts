import { createI18n } from 'vue-i18n';

export type Messages = Record<'en' | 'zh', Record<string, unknown>>;

export function createHostI18n(languages: readonly string[]) {
	const locale =
		languages
			.map((language) => language.split('-')[0])
			.find((language) => language === 'en' || language === 'zh') ?? 'en';
	return createI18n({ legacy: false, locale, fallbackLocale: 'en', messages: { en: {}, zh: {} } });
}

export type HostI18n = ReturnType<typeof createHostI18n>;
