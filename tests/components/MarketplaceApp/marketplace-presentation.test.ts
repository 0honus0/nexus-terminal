import { expect, it } from 'vitest';
import { marketplaceInstalledDescription } from '../../../frontend/app/marketplace/marketplace-presentation.js';

it('uses the installed description with locale and legacy fallbacks', () => {
	const installed = {
		description: ' Installed package ',
		localizedDescriptions: { 'zh-CN': ' 已安装包 ', 'fr-FR': ' ' },
	};
	expect(marketplaceInstalledDescription(installed, 'zh')).toBe('已安装包');
	expect(marketplaceInstalledDescription(installed, 'en-US')).toBe('Installed package');
	expect(marketplaceInstalledDescription(installed, 'fr-FR')).toBe('Installed package');
	expect(marketplaceInstalledDescription({}, 'zh')).toBeUndefined();
});
