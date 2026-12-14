import assert from 'node:assert/strict';
import { test } from 'node:test';
import { appMessages } from '../../../frontend/shell/startup/app-messages.js';
import { backupMessages } from '../../../frontend/app/backup/backup-messages-api.js';
import { marketplaceMessages } from '../../../frontend/app/marketplace/marketplace-messages-api.js';
import { settingsMessages } from '../../../frontend/app/settings/settings-messages-api.js';
import { logViewerMessages } from '../../../frontend/app/log/log-messages-api.js';

function messageParameters(value: unknown): unknown {
	// 英文复数分支可重复引用同一个参数。
	if (typeof value === 'string') return new Set(value.match(/\{\w+\}/gu));
	assert.ok(value && typeof value === 'object');
	return Object.fromEntries(Object.entries(value).map(([key, text]) => [key, messageParameters(text)]));
}

test('桌面整合两种语言的应用文案与通知，保留相同插值参数', () => {
	assert.deepEqual(messageParameters(appMessages.zh), messageParameters(appMessages.en));
	for (const locale of ['en', 'zh'] as const) {
		const messages = appMessages[locale];
		assert.deepEqual(messages.logViewer, logViewerMessages[locale]);
		const codes = new Set<string>();
		for (const resource of [backupMessages[locale], marketplaceMessages[locale], settingsMessages[locale]]) {
			const { notices, ...views } = resource;
			for (const [key, value] of Object.entries(views)) assert.deepEqual(Reflect.get(messages, key), value);
			for (const [code, text] of Object.entries(notices)) {
				assert.equal(codes.has(code), false, code);
				codes.add(code);
				assert.equal(Reflect.get(messages.notices, code), text);
			}
		}
	}
});
