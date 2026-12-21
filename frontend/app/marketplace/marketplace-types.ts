import { z } from 'zod';
import { PluginManifestSchema, PluginPackageNameSchema } from '../../plugin/runtime/plugin-manifest-types.js';
import { RepositorySourceSchema } from '../../plugin/registry/registry-types.js';

export const MarketplacePluginId = '@nexus-terminal/marketplace';

const MarketplacePluginIssueSchema = z.enum([
	'MARKETPLACE_PACKAGE_MISSING',
	'MARKETPLACE_PACKAGE_IDENTITY_MISMATCH',
	'MARKETPLACE_PACKAGE_INVALID',
	'MARKETPLACE_RUNTIME_CONFLICT',
	'MARKETPLACE_PLUGIN_START_FAILED',
	'MARKETPLACE_PLUGIN_STOP_FAILED',
	'MARKETPLACE_FRONTEND_INVALID',
	'MARKETPLACE_BACKEND_INVALID',
	'MARKETPLACE_INSTALL_PLAN_CHANGED',
	'MARKETPLACE_PLUGIN_FETCH_FAILED',
	'MARKETPLACE_PLUGIN_REQUIRED',
	'MARKETPLACE_PLUGIN_DATA_CLEAR_FAILED',
	'MARKETPLACE_PLUGIN_DATA_REFERENCED',
]);

export const MarketplaceCleanupSchema = z.strictObject({ restartRequired: z.boolean() });

export const MarketplaceInventoryTopic = 'marketplace.inventory';

export const MarketplaceCleanupTopic = 'marketplace.cleanup';

export const MarketplaceSetEnabledInputSchema = z.strictObject({
	pluginId: z.string().min(1).max(214),
	enabled: z.boolean(),
	impactRevision: z.hash('sha256').optional(),
});

function validMarketplaceEnabledImpact({
	enabled,
	impactRevision,
}: z.infer<typeof MarketplaceSetEnabledInputSchema>): boolean {
	return enabled ? impactRevision === undefined : impactRevision !== undefined;
}

const MarketplaceSetEnabledChangeSchema = MarketplaceSetEnabledInputSchema.extend({
	action: z.literal('set-enabled'),
}).refine(validMarketplaceEnabledImpact, { path: ['impactRevision'] });

export const MarketplaceOptionalServicesSchema = z
	.array(PluginPackageNameSchema)
	.refine((ids) => new Set(ids).size === ids.length);

const MarketplaceInstallChangeSchema = z.strictObject({
	action: z.literal('install'),
	pluginId: PluginPackageNameSchema,
	target: RepositorySourceSchema,
	optionalServices: MarketplaceOptionalServicesSchema.optional(),
	revision: z.hash('sha256'),
});

export const MarketplaceUninstallChangeSchema = z.strictObject({
	action: z.literal('uninstall'),
	pluginId: PluginPackageNameSchema,
	data: z.enum(['keep', 'clear']),
	revision: z.hash('sha256'),
});

const MarketplaceClearDataChangeSchema = z.strictObject({
	action: z.literal('clear-data'),
	pluginId: PluginPackageNameSchema,
});

export const MarketplaceRetainedDataSchema = z.strictObject({
	pluginId: PluginPackageNameSchema,
	version: PluginManifestSchema.shape.version,
});

export const MarketplaceInstallAttemptSchema = z.strictObject({
	target: RepositorySourceSchema,
	state: z.enum(['installing', 'interrupted', 'failed']),
});

export type MarketplaceInstallAttempt = z.infer<typeof MarketplaceInstallAttemptSchema>;

export const MarketplaceOperationSchema = z.strictObject({
	id: z.uuid(),
	observationId: z.uuid().optional(),
	change: z.discriminatedUnion('action', [
		MarketplaceSetEnabledChangeSchema,
		MarketplaceInstallChangeSchema,
		MarketplaceUninstallChangeSchema,
		MarketplaceClearDataChangeSchema,
	]),
	state: z.enum(['queued', 'running', 'succeeded', 'failed']),
	createdAt: z.iso.datetime(),
	finishedAt: z.iso.datetime().optional(),
	committed: z.boolean(),
	completedPackages: z.array(PluginPackageNameSchema).optional(),
	step: z
		.strictObject({
			phase: z.enum(['validate', 'download', 'register', 'activate']),
			pluginId: PluginPackageNameSchema,
		})
		.optional(),
	error: MarketplacePluginIssueSchema.or(z.literal('MARKETPLACE_OPERATION_FAILED')).optional(),
});

export type MarketplaceOperation = z.infer<typeof MarketplaceOperationSchema>;

export const MarketplaceOperationsSchema = z.array(MarketplaceOperationSchema);

export const MarketplaceOperationsTopic = 'marketplace.operations';
