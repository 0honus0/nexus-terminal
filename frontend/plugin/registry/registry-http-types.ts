import { z } from 'zod';
import { PluginRuntimeInfoSchema } from '../services/plugin-state-types.js';
import { PluginFrontendSchema } from './registry-types.js';

export const pluginFrontendPath = '/registry/frontends';

export const pluginFrontendBase = `/api${pluginFrontendPath}`;

export const pluginPreloginPath = `${pluginFrontendPath}/prelogin`;

const PluginPreloginEntrySchema = PluginFrontendSchema.extend({
	backend: PluginRuntimeInfoSchema.unwrap().pick({ runtime: true, readiness: true }).nullable(),
});

export const PluginPreloginSchema = z.strictObject({ items: z.array(PluginPreloginEntrySchema) });
