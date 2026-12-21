import type { InventoryProvider } from '../../plugin/registry/plugin-inventory-api.js';
import type { PluginHttpClientApi } from '../../plugin/services/plugin-http-client-api.js';
import type { PluginStateClientApi } from '../../plugin/services/plugin-state-client-api.js';
import { MarketplaceInventoryTopic } from './marketplace-types.js';
import { InstalledPluginListSchema, InventoryRevisionSchema } from './marketplace-http-types.js';

export class MarketplaceInventory implements InventoryProvider {
	constructor(
		private readonly http: PluginHttpClientApi,
		private readonly state: PluginStateClientApi,
	) {}

	read(signal: AbortSignal) {
		return this.http.json('/manager/plugins', InstalledPluginListSchema, { signal });
	}

	subscribe(observer: Parameters<InventoryProvider['subscribe']>[0], signal: AbortSignal) {
		return this.state.subscribe(MarketplaceInventoryTopic, InventoryRevisionSchema, observer, signal);
	}
}
