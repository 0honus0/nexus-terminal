import assert from 'node:assert/strict';
import { test } from 'node:test';
import { PluginScope } from '../../../frontend/plugin/services/plugin-api.js';

test('作用域按逆序释放资源，登记期间和关闭后的迟到资源均被清理', async () => {
	const reported: unknown[] = [];
	const scope = new PluginScope((cause) => reported.push(cause));
	const cleaned: string[] = [];
	const failure = new Error('release failed');
	const lateFailure = new Error('late release failed');
	const entered = Promise.withResolvers<void>();
	const resume = Promise.withResolvers<void>();
	scope.onDispose(() => {
		cleaned.push('first');
	});
	const release = scope.onDispose(() => assert.fail('removed cleanup must not run'));
	release();
	scope.onDispose(async () => {
		cleaned.push('second');
		entered.resolve();
		await resume.promise;
		throw failure;
	});

	const closing = scope.close();
	const rejected = assert.rejects(closing, (error: AggregateError) => {
		assert.deepEqual(error.errors, [failure]);
		return true;
	});
	assert.equal(scope.close(), closing);
	assert.equal(scope.signal.aborted, true);
	try {
		await entered.promise;
		scope.onDispose(() => {
			cleaned.push('while closing');
		});
	} finally {
		resume.resolve();
		await rejected;
	}
	assert.deepEqual(cleaned, ['second', 'while closing', 'first']);
	assert.deepEqual(reported, []);
	scope.onDispose(() => {
		throw lateFailure;
	});
	await Promise.resolve();
	assert.deepEqual(reported, [lateFailure]);
});
