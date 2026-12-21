import {
	PluginStatus,
	type PluginReadiness,
	type PluginRuntimeInfo,
	type PluginRuntimeIssue,
} from '../services/plugin-state-types.js';
import type { PluginBackendState } from '../contributions/plugin-context-api.js';
import type { PluginManifest } from './plugin-manifest-types.js';

/** 安装记录与运行时分开发布，装配层只提供合并所需的事实。 */
export interface PluginInstallation {
	readonly version: string;
	readonly enabled: boolean;
	readonly kind: PluginManifest['nexus']['kind'] | null;
	readonly hasBackend: boolean | null;
	readonly runtime: PluginRuntimeInfo | null;
	readonly issue: string | null;
	readonly blocked?: PluginRuntimeIssue;
}

export interface PluginStatusInfo {
	readonly version: string;
	readonly status: PluginStatus;
	/** 对应版本的全部贡献已发布。待配置实例也可能已经激活。 */
	readonly activated: boolean;
	/** 可用时的唯一启动入口，或待配置时的目标入口。 */
	readonly entryKey?: string;
	readonly failure?: string;
}

export type PluginStatuses = ReadonlyMap<string, PluginStatusInfo>;

export type BrowserPluginFailure = 'PLUGIN_DEPENDENCY_CYCLE' | 'PLUGIN_START_FAILED' | 'PLUGIN_STOP_FAILED';

interface PluginStatusInput {
	readonly version: string;
	readonly installation?: PluginInstallation;
	readonly blocked?: boolean;
	readonly live?: PluginRuntimeInfo;
	readonly backend?: PluginBackendState | null;
	readonly failure?: BrowserPluginFailure;
	readonly activated?: PluginReadiness;
	readonly applications?: readonly { readonly id: string; readonly key: string }[];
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

/** 只合并目标版本的状态。没有应用贡献的扩展同样由运行时报告激活结果。 */
export function resolvePluginStatus(input: PluginStatusInput): PluginStatusInfo {
	const { installation, live, failure } = input;
	const version = installation?.version ?? input.version;
	const matches = version === input.version;
	const frontend = matches ? input.activated : undefined;
	const base = { version, activated: !!frontend };
	const snapshot = live?.version === version ? live : installation?.runtime;
	const runtime = snapshot?.version === version ? snapshot : undefined;
	const backend = runtime ?? (matches ? input.backend : undefined);
	if (input.blocked || installation?.blocked) return { ...base, status: PluginStatus.Blocked };
	if (backend?.runtime === 'stopping') return { ...base, status: PluginStatus.Stopping };
	if (installation && !installation.enabled) return { ...base, status: PluginStatus.Disabled };
	if (installation?.issue) return { ...base, status: PluginStatus.Failed, failure: installation.issue };
	if (runtime?.issues.some(({ code }) => dependencyIssues[code])) return { ...base, status: PluginStatus.Blocked };
	if (backend?.runtime === 'failed')
		return { ...base, status: PluginStatus.Failed, failure: runtime?.issues[0]?.code };
	if (matches && failure)
		return { ...base, status: dependencyIssues[failure] ? PluginStatus.Blocked : PluginStatus.Failed, failure };
	if (backend?.runtime === 'stopped' || (!backend && installation && installation.hasBackend !== false))
		return { ...base, status: PluginStatus.Unavailable };
	if (!frontend || backend?.runtime === 'starting') return { ...base, status: PluginStatus.Starting };

	// 清单确认前可以报告自身状态，尚不能向安装向导交付入口。
	const applications = installation ? (input.applications ?? []) : [];
	const single = applications.length === 1 ? applications[0] : undefined;
	const pending = backend?.readiness.state === 'pending' ? backend.readiness : frontend;
	if (pending.state === 'pending') {
		if (!pending.reason) return { ...base, status: PluginStatus.Starting };
		const id = pending.reason.applicationId;
		const entry = id ? applications.find((entry) => entry.id === id) : single;
		return { ...base, status: PluginStatus.Configuration, entryKey: entry?.key };
	}
	return {
		...base,
		status: PluginStatus.Available,
		entryKey: installation?.kind === 'application' ? single?.key : undefined,
	};
}

/** 安装清单与实例可能先后更新，旧实例和安装向导都只读取自己版本的结果。 */
export function pluginStatusForVersion(
	statuses: PluginStatuses,
	id: string,
	version: string,
): PluginStatusInfo | undefined {
	const info = statuses.get(id);
	return info?.version === version ? info : undefined;
}
