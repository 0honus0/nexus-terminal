import { afterEach, expect, it, vi } from 'vitest';
import { flushPromises } from '@vue/test-utils';
import { effectScope, nextTick, shallowRef } from 'vue';
import { LayoutProfileSchema, resolveLayoutProfile } from '../../../src/layout/layout-api.js';
import { PluginScope } from '../../../src/plugin/plugin-api.js';
import type { PluginContextApi } from '../../../src/plugin/plugin-api.browser.js';
import { WindowApi, type WindowApplication } from '../../../src/window/browser/window-api.js';
import { WindowChrome } from '../../../src/window/browser/window-chrome.js';

const settings: WindowApplication = {
	key: 'settings',

	label: () => 'Settings',
};
const logs: WindowApplication = {
	key: 'logs',

	label: () => 'Logs',
};

afterEach(() => localStorage.clear());

it.each([
	[0, 'compact'],
	[639.99, 'compact'],
	[640, 'medium'],
	[1199.99, 'medium'],
	[1200, 'wide'],
])('classifies the layout at %s CSS pixels', (width, expected) => {
	const scope = effectScope();
	try {
		const windows = scope.run(() => new WindowApi({ report: vi.fn() }, () => false))!;
		if (width > 0) windows.resize(width, 900);
		expect(windows.profile.value).toBe(LayoutProfileSchema.parse(expected));
		expect(resolveLayoutProfile(width)).toBe(expected);
	} finally {
		scope.stop();
	}
});

it('keeps an existing window focused and ignores a late exit from its previous instance', () => {
	const scope = effectScope();
	const windows = scope.run(() => new WindowApi({ report: vi.fn() }, () => false))!;
	try {
		windows.resize(1440, 900);
		const first = windows.open(settings)!;
		const other = windows.open(logs)!;
		expect(windows.active.value).toBe(other);
		expect(windows.open(settings)).toBe(first);
		expect(windows.active.value).toBe(first);
		windows.requestClose(first);
		expect(windows.active.value).toBe(other);
		const next = windows.open(settings)!;
		windows.finishExit(first);
		expect(next.id).not.toBe(first.id);
		expect(windows.items.value).toEqual([other, next]);
		expect(windows.active.value).toBe(next);
	} finally {
		windows.close();
		scope.stop();
	}
});

it('waits for the old view to drain before reattaching a window whose dependency recovers', async () => {
	const scope = effectScope();
	const owner = new PluginScope(() => {});
	let blocked = false;
	const windows = scope.run(() => new WindowApi({ report: vi.fn() }, () => blocked))!;
	const released = Promise.withResolvers<void>();
	const application: WindowApplication = {
		key: '@test/window:applications:daily',

		label: () => 'Daily',

		plugin: {
			id: 'daily',
			key: '@test/window:applications:daily',
			kind: 'applications',
			label: 'Daily',
			instance: Symbol(),
			lifetime: owner,
			context: { self: { id: '@test/window' } } as PluginContextApi,

			component: () => null,
		},
	};
	try {
		windows.resize(1440, 900);
		const item = windows.open(application)!;
		const old = item.pluginView!.api;
		old.onDispose(() => released.promise);
		old.maximize();
		blocked = true;
		windows.syncPluginViews();
		expect(old.signal.aborted).toBe(true);
		blocked = false;
		windows.syncPluginViews();
		expect(item.pluginView).toBeUndefined();
		released.resolve();
		await flushPromises();
		const current = item.pluginView?.api;
		expect(current).toBeDefined();
		expect(current).not.toBe(old);
		expect(current?.state.value).toEqual({ focused: true, mode: 'maximized' });
		expect(windows.items.value).toEqual([item]);
	} finally {
		released.resolve();
		windows.close();
		await owner.close();
		scope.stop();
	}
});

it('a pending title action does not repeat or block other actions, and withdrawn entries cannot run', async () => {
	const scope = new PluginScope(() => {});
	const report = vi.fn();
	const chrome = new WindowChrome(scope, { report });
	const gate = Promise.withResolvers<void>();
	const items = shallowRef([
		{ id: 'save', label: 'Save' },
		{ id: 'copy', label: 'Copy' },
	]);
	const selected = vi.fn((id: string) => (id === 'save' ? gate.promise : undefined));
	try {
		const release = chrome.registerActions({ items, onSelect: selected });
		const { registration } = chrome.actions.value[0]!;
		chrome.action(registration, 'save');
		chrome.action(registration, 'save');
		chrome.action(registration, 'copy');
		expect(selected.mock.calls).toEqual([
			['save', undefined],
			['copy', undefined],
		]);
		expect(chrome.actions.value[0]?.busy).toBe(true);
		items.value = [{ id: 'save', label: 'Save' }];
		chrome.action(registration, 'copy');
		release();
		chrome.action(registration, 'save');
		expect(selected).toHaveBeenCalledTimes(2);
		await scope.close();
		gate.reject(new Error('late response'));
		await nextTick();
		expect(chrome.actions.value).toEqual([]);
		expect(report).not.toHaveBeenCalled();
	} finally {
		gate.resolve();
		await scope.close();
	}
});
