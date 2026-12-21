import {
	Fingerprint,
	FolderOpen,
	KeyRound,
	Monitor,
	Palette,
	Server,
	ShieldCheck,
	SquareTerminal,
	Terminal,
	Wrench,
} from '@lucide/vue';
import type { Component } from 'vue';

export interface PluginIconAppearance {
	readonly component: Component;
	readonly color?: string;
}

const icons: ReadonlyMap<string, PluginIconAppearance> = new Map([
	['fingerprint', { component: Fingerprint, color: 'var(--ui-app-rose)' }],
	['folder-open', { component: FolderOpen, color: 'var(--ui-app-copper)' }],
	['key-round', { component: KeyRound, color: 'var(--ui-app-amber)' }],
	['monitor', { component: Monitor, color: 'var(--ui-app-blue)' }],
	['palette', { component: Palette, color: 'var(--ui-app-slate)' }],
	['server', { component: Server }],
	['shield-check', { component: ShieldCheck, color: 'var(--ui-app-cyan)' }],
	['square-terminal', { component: SquareTerminal }],
	['terminal', { component: Terminal }],
	['wrench', { component: Wrench }],
]);

export function resolvePluginIconAppearance(icon?: string): PluginIconAppearance | undefined {
	return icon ? icons.get(icon) : undefined;
}

export function resolvePluginIcon(icon?: string): Component | undefined {
	return resolvePluginIconAppearance(icon)?.component;
}
