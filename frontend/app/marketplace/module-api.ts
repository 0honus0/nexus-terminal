import { MarketplaceInventory } from './inventory-provider.js';
import { MarketplacePluginId } from './marketplace-types.js';
import type { AppRegistrar } from '../../hostapi/app-api.js';
import { marketplaceMessages } from './marketplace-messages-api.js';

export function register(app: AppRegistrar) {
	app.use({
		id: MarketplacePluginId,
		messages: marketplaceMessages,

		register({ app, host }) {
			host.plugins.registerInventory(new MarketplaceInventory(app.http, app.state));
		},

		desktop: {
			order: 10,

			load: () => import('./desktop.js'),
		},
	});
}
