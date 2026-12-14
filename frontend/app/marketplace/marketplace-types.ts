import { z } from 'zod';
import {
	PluginDisplayNameSchema,
	PluginIconSchema,
	PluginKindSchema,
	PluginManifestSchema,
	PluginPackageNameSchema,
} from '../../plugin/runtime/plugin-manifest-types.js';
import { PluginRuntimeInfoSchema, PluginRuntimeIssueSchema } from '../../plugin/runtime/plugin-state-types.js';

export const MarketplacePluginId = '@nexus-terminal/marketplace';

/** 浏览器可加载的产物；后端就绪状态由 plugin.runtime 提供。 */
export const MarketplaceFrontendSchema = z.strictObject({
	pluginId: PluginPackageNameSchema,
	version: PluginManifestSchema.shape.version,
	dependsOn: PluginManifestSchema.shape.nexus.shape.dependsOn.unwrap(),
	optionalServices: PluginManifestSchema.shape.nexus.shape.optionalServices,
	entryURL: z.string().startsWith('/').nullable(),
	hasBackend: z.boolean(),
});

export type MarketplaceFrontend = z.infer<typeof MarketplaceFrontendSchema>;

export const MarketplaceFrontendsSchema = z.array(MarketplaceFrontendSchema);

export const MarketplaceFrontendsTopic = { name: 'marketplace.frontends', pluginId: MarketplacePluginId } as const;

export const MarketplaceCleanupSchema = z.strictObject({ restartRequired: z.boolean() });

export const MarketplaceCleanupTopic = { name: 'marketplace.cleanup', pluginId: MarketplacePluginId } as const;

export const MarketplaceRepositorySourceSchema = z.strictObject({
	kind: z.literal('repository'),
	repositoryId: z.uuid(),
	pluginId: PluginPackageNameSchema,
	version: PluginManifestSchema.shape.version,
});

export type MarketplaceRepositorySource = z.infer<typeof MarketplaceRepositorySourceSchema>;

export const MarketplacePluginSourceSchema = z.discriminatedUnion('kind', [
	z.strictObject({ kind: z.literal('local') }),
	MarketplaceRepositorySourceSchema,
]);

export type MarketplacePluginSource = z.infer<typeof MarketplacePluginSourceSchema>;

export const MarketplacePluginIssueSchema = z.enum([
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

export type MarketplacePluginIssue = z.infer<typeof MarketplacePluginIssueSchema>;

/** 启用意图持久化。运行状态和诊断来自本次宿主进程。 */
export const MarketplacePluginSchema = z.strictObject({
	pluginId: z.string().min(1),
	version: z.string().min(1),
	kind: PluginKindSchema.nullable(),
	hasBackend: z.boolean().nullable(),
	dependsOn: PluginManifestSchema.shape.nexus.shape.dependsOn.unwrap(),
	optionalServices: PluginManifestSchema.shape.nexus.shape.optionalServices,
	icon: PluginIconSchema.optional(),
	displayName: PluginDisplayNameSchema.optional(),
	localizedNames: z.record(z.string(), PluginDisplayNameSchema).optional(),
	description: z.string().optional(),
	localizedDescriptions: z.record(z.string(), z.string()).optional(),
	source: MarketplacePluginSourceSchema,
	enabled: z.boolean(),
	runtime: PluginRuntimeInfoSchema.nullable(),
	issue: MarketplacePluginIssueSchema.nullable(),
	blocked: PluginRuntimeIssueSchema.optional(),
});

export type MarketplacePlugin = z.infer<typeof MarketplacePluginSchema>;

export interface MarketplaceDependencyBlock {
	readonly pluginId: string;
	readonly reason: 'disabled' | 'missing';
}

export const MarketplaceSetEnabledInputSchema = z.strictObject({
	pluginId: z.string().min(1).max(214),
	enabled: z.boolean(),
	impactRevision: z.hash('sha256').optional(),
});

export function validMarketplaceEnabledImpact({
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
	target: MarketplaceRepositorySourceSchema,
	optionalServices: MarketplaceOptionalServicesSchema.optional(),
	revision: z.hash('sha256'),
});

export const MarketplaceUninstallChangeSchema = z.strictObject({
	action: z.literal('uninstall'),
	pluginId: PluginPackageNameSchema,
	data: z.enum(['keep', 'clear']),
	revision: z.hash('sha256'),
});

export const MarketplaceClearDataChangeSchema = z.strictObject({
	action: z.literal('clear-data'),
	pluginId: PluginPackageNameSchema,
});

export const MarketplaceRetainedDataSchema = z.strictObject({
	pluginId: PluginPackageNameSchema,
	version: PluginManifestSchema.shape.version,
});

export const MarketplaceInstallAttemptSchema = z.strictObject({
	target: MarketplaceRepositorySourceSchema,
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

export const MarketplaceOperationsTopic = { name: 'marketplace.operations', pluginId: MarketplacePluginId } as const;
