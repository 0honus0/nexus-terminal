#!/usr/bin/env bash
set -euo pipefail

image=${1:?Pass the local image tag}
container=$(docker run --detach --volume /app/data --publish 127.0.0.1::8080 "$image")
trap 'docker rm --force --volumes "$container" >/dev/null 2>&1 || true' EXIT

binding=$(docker port "$container" 8080/tcp)
if ! NEXUS_SMOKE_ORIGIN="http://$binding" node --input-type=module <<'JS'
import assert from 'node:assert/strict';
import { setTimeout } from 'node:timers/promises';


const origin = process.env.NEXUS_SMOKE_ORIGIN;
const ready = AbortSignal.timeout(20_000);
for (;;) {
	try {
		const state = await fetch(origin + '/api/auth/state', { signal: ready });
		await state.body?.cancel();
		if (state.ok) break;
	} catch {
		ready.throwIfAborted();
	}
	await setTimeout(100, undefined, { signal: ready });
}

const signal = AbortSignal.timeout(15_000);
const frontend = await fetch(origin, { signal });
assert.equal(frontend.status, 200);
const asset = (await frontend.text()).match(/src="(\/assets\/[^"]+\.js)"/)?.[1];
assert.ok(asset);
const script = await fetch(origin + asset, { headers: { 'accept-encoding': 'gzip' }, signal });
assert.equal(script.status, 200);
assert.match(script.headers.get('content-type'), /javascript/);
assert.equal(script.headers.get('content-encoding'), 'gzip');
assert.match(script.headers.get('cache-control'), /immutable/);
const identity = await fetch(origin + asset, { headers: { 'accept-encoding': 'identity' }, signal });
assert.equal(identity.status, 200);
assert.ok(Number(script.headers.get('content-length')) > 0);
assert.ok(Number(script.headers.get('content-length')) < Number(identity.headers.get('content-length')));
assert.equal(await script.text(), await identity.text());

const input = JSON.stringify({ username: 'smoke', password: 'fixture-owner' });
const headers = { 'content-type': 'application/json', origin };
const setup = '/api/auth/initialize';
const denied = await fetch(origin + setup, {
	method: 'POST',
	headers: { ...headers, origin: 'https://cross-site.invalid' },
	body: input,
	signal,
});
assert.equal(denied.status, 403);
await denied.body.cancel();
const forwarded = {
	'x-forwarded-for': '192.0.2.23',
	'x-forwarded-proto': 'https',
	'x-forwarded-host': 'proxy.invalid',
	forwarded: 'for=192.0.2.23;proto=https;host=proxy.invalid',
};
const login = await fetch(origin + setup, { method: 'POST', headers: { ...headers, ...forwarded }, body: input, signal });
assert.equal(login.status, 201, await login.clone().text());
assert.match(login.headers.get('ratelimit') ?? '', /\br=9;/);
const cookie = login.headers.get('set-cookie')?.split(';')[0];
assert.ok(cookie);
await login.body.cancel();

const samePeer = await fetch(origin + '/api/auth/login', {
	method: 'POST',
	headers: { ...headers, 'x-forwarded-for': '198.51.100.42' },
	body: input,
	signal,
});
assert.equal(samePeer.status, 200, await samePeer.clone().text());
assert.match(samePeer.headers.get('ratelimit') ?? '', /\br=8;/);
await samePeer.body.cancel();

const settings = '/api/plugins/' + encodeURIComponent('@nexus-terminal/settings') + '/preferences';
const marketplace = '/api/plugins/' + encodeURIComponent('@nexus-terminal/marketplace');
const repositories = await fetch(origin + marketplace + '/repositories', { headers: { cookie }, signal });
assert.equal(repositories.status, 200);
const { items } = await repositories.json();
assert.equal(items.length, 1);
assert.equal(items[0].official, true);
const catalog = process.env.RELEASE_CHANNEL === 'latest' ? 'main/catalog.json' : 'dev/catalog-dev.json';
assert.equal(items[0].url, 'https://raw.githubusercontent.com/0honus0/nexus-plugin/' + catalog);
for (const path of [marketplace + '/plugins', settings]) {
	const response = await fetch(origin + path, { headers: { cookie }, signal });
	assert.equal(response.status, 200, path);
	await response.json();
}
JS
then
	docker logs "$container" >&2
	exit 1
fi

docker exec "$container" /nexus healthcheck
docker stop --time 10 "$container" >/dev/null
if [[ "$(docker inspect --format '{{.State.ExitCode}}' "$container")" != 0 ]]; then
	docker logs "$container" >&2
	exit 1
fi
