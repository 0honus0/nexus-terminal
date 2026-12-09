import assert from 'node:assert/strict';
import { test } from 'node:test';
import { LogApi, LogWriter } from '../../../src/log/node/log-api.js';
import { PluginScope } from '../../../src/plugin/plugin-api.js';
import { CodedError } from '../../../src/utils/error.js';

test('本体日志保留带码异常的原因，插件日志绑定来源、脱敏并随实例撤销', async (t) => {
	const lines: string[] = [];
	const log = new LogApi(new LogWriter({}, { write: (line) => lines.push(line) }));
	const scope = new PluginScope(() => {});
	t.after(() => scope.close());
	const plugin = log.bind('@test/log', scope);
	const cause = new Error('fixture cause');
	const error = new CodedError('FIXTURE_HOST_FAILURE', { cause });
	assert.equal(error.cause, cause);
	log.report({ level: 'error', source: 'fixture', code: error.code, cause: error });
	plugin.report({ level: 'warn', code: 'FIXTURE_NOTICE', params: { 'Access-Token': 'fixture-token', count: 2 } });
	await scope.close();
	plugin.report({ level: 'error', code: 'FIXTURE_LATE' });

	assert.equal(lines.length, 2);
	const host = JSON.parse(lines[0]!);
	assert.equal(host.code, 'FIXTURE_HOST_FAILURE');
	assert.equal(host.err.type, 'CodedError');
	assert.equal(host.err.cause.message, 'fixture cause');
	assert.match(host.err.cause.stack, /^Error: fixture cause/u);
	const entry = JSON.parse(lines[1]!);
	assert.equal(entry.source, '@test/log');
	assert.equal(entry.pluginId, '@test/log');
	assert.equal(entry.code, 'FIXTURE_NOTICE');
	assert.deepEqual(entry.params, { 'Access-Token': '[Redacted]', count: 2 });
});

test('本地输出写入失败后，日志调用继续可用', () => {
	const written: unknown[] = [];
	const log = new LogApi({
		write(_level, fields) {
			if (fields.code === 'WRITE_FAILED') throw new Error('fixture destination unavailable');
			written.push(fields.code);
		},
	});
	assert.doesNotThrow(() => log.report({ level: 'error', source: 'fixture', code: 'WRITE_FAILED' }));
	log.report({ level: 'info', source: 'fixture', code: 'WRITE_RECOVERED' });
	assert.deepEqual(written, ['WRITE_RECOVERED']);
});
