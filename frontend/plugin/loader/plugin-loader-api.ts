import type { AppRegistrar } from '../../hostapi/app-api.js';

// Discover declarations only. Desktop views are imported on demand.
const entries = import.meta.glob<(app: AppRegistrar) => void>('../../app/*/module-api.ts', {
	eager: true,
	import: 'register',
});

export function registerPlugins(app: AppRegistrar): void {
	for (const register of Object.values(entries)) register(app);
}
