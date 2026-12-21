<script setup lang="ts">
	import { computed, nextTick, ref, useTemplateRef, watch } from 'vue';
	import { useI18n } from 'vue-i18n';
	import { ScrollText, Search, Trash2 } from '@lucide/vue';
	import {
		UiButton,
		UiEmptyState,
		UiInput,
		UiSelect,
		UiScrollArea,
		UiToolbar,
	} from '../../ui/components/ui-components-api.js';
	import { LogLevelSchema } from '../../platform/log/log-types.js';
	import type { LogHistoryApi } from '../../platform/log/log-api.js';
	import LogRow from './LogRow.vue';

	const { history, minimized } = defineProps<{ history: LogHistoryApi; minimized: boolean }>();
	const { t, te, locale } = useI18n({ useScope: 'global' });
	const search = ref('');
	const level = ref('all');
	const results = useTemplateRef<InstanceType<typeof UiScrollArea>>('results');
	const list = useTemplateRef<HTMLOListElement>('list');
	let anchor: { row: HTMLElement; offset: number } | undefined;
	// WindowFrame restores a pixel offset. Prepending records while hidden moves
	// the keyed rows, so keep the first visible row and its in-row position.
	watch(
		() => minimized,
		async (hidden) => {
			const viewport = list.value?.closest<HTMLElement>('[data-ui-scroll-viewport]');
			if (hidden) {
				anchor = undefined;
				if (!viewport?.scrollTop || !list.value) return;
				for (const row of list.value.children) {
					if (row instanceof HTMLElement && row.offsetTop + row.offsetHeight > viewport.scrollTop) {
						anchor = { row, offset: row.offsetTop - viewport.scrollTop };
						break;
					}
				}
				return;
			}
			const saved = anchor;
			anchor = undefined;
			if (!saved || !viewport) return;
			await nextTick();
			if (minimized || !list.value) return;
			// The 500-record cap may have evicted the original anchor.
			viewport.scrollTop = list.value.contains(saved.row) ? saved.row.offsetTop - saved.offset : 0;
		},
	);
	const query = computed(() => search.value.trim().toLocaleLowerCase(locale.value));
	// A different filter starts at the newest match; incoming logs keep the reader's position.
	watch([query, level], () => results.value?.scrollTop(), { flush: 'post' });
	// Keep the rendered snapshot so scroll and expanded details survive minimizing.
	const records = computed<LogHistoryApi['entries']['value']>((previous) =>
		minimized && previous ? previous : history.entries.value,
	);
	const filtered = computed(() => !!query.value || level.value !== 'all');
	const timeFormat = computed(() => new Intl.DateTimeFormat(locale.value, { timeStyle: 'medium' }));
	const labels = computed(() => ({
		details: t('logViewer.details'),
		event: t('logViewer.event'),
		source: t('logViewer.source'),
		plugin: t('logViewer.plugin'),
		correlation: t('logViewer.correlation'),
		params: t('logViewer.params'),
		levels: Object.fromEntries(LogLevelSchema.options.map((value) => [value, t('logViewer.levels.' + value)])),
	}));
	const options = computed(() => [
		{ value: 'all', label: t('logViewer.all') },
		...LogLevelSchema.options.map((value) => ({ value, label: labels.value.levels[value]! })),
	]);
	const entries = computed(() => {
		const language = locale.value;
		const keyword = query.value;
		return records.value
			.flatMap((entry) => {
				const severity = entry.level;
				if (level.value !== 'all' && severity !== level.value) return [];
				const key = 'notices.' + entry.code;
				const message = entry.useHostMessages && te(key) ? t(key, { ...entry.params }) : entry.code;
				if (
					keyword &&
					![message, entry.code, entry.source, entry.pluginId, entry.correlationId].some((value) =>
						value?.toLocaleLowerCase(language).includes(keyword),
					) &&
					!JSON.stringify(entry.params)?.toLocaleLowerCase(language).includes(keyword)
				)
					return [];
				return [{ entry, message }];
			})
			.reverse();
	});
</script>

<template>
	<section class="log-app">
		<header class="log-header">
			<div class="log-heading">
				<span class="log-heading__icon"><ScrollText :size="23" aria-hidden="true" /></span>
				<div>
					<h2>{{ t('logViewer.session') }}</h2>
					<p>{{ t('logViewer.retention', { limit: history.limit }) }}</p>
				</div>
			</div>
			<span class="log-count">{{ t(filtered ? 'logViewer.matching' : 'logViewer.count', entries.length) }}</span>
		</header>
		<UiToolbar class="log-toolbar">
			<UiInput
				v-model="search"
				type="search"
				:aria-label="t('logViewer.search')"
				:placeholder="t('logViewer.searchPlaceholder')"
				><template #leading><Search :size="17" aria-hidden="true" /></template
			></UiInput>
			<template #actions
				><UiSelect
					v-model="level"
					appearance="filled"
					content-align="end"
					:options="options"
					:aria-label="t('logViewer.level')"
				/>
				<UiButton
					class="log-clear"
					icon-only
					appearance="soft"
					tone="danger"
					density="default"
					:aria-label="t('logViewer.clear')"
					:title="t('logViewer.clear')"
					:disabled="!records.length"
					@click="history.clear()"
					><Trash2 :size="16"
				/></UiButton>
			</template>
		</UiToolbar>
		<UiScrollArea ref="results" class="log-results" :aria-label="t('logViewer.title')">
			<UiEmptyState
				v-if="!entries.length"
				:icon="ScrollText"
				:title="t(records.length ? 'logViewer.noMatches' : 'logViewer.empty')"
				:description="t(records.length ? 'logViewer.noMatchesHint' : 'logViewer.emptyHint')"
			/>
			<ol v-else ref="list" class="log-list">
				<LogRow
					v-for="{ entry, message } in entries"
					:key="entry.id"
					:entry="entry"
					:message="message"
					:labels="labels"
					:time-format="timeFormat"
				/>
			</ol>
		</UiScrollArea>
	</section>
</template>

<style scoped>
	.log-app {
		--_log-surface: light-dark(rgba(255, 255, 255, 0.8), rgba(32, 29, 46, 0.78));
		--_log-edge: light-dark(
			color-mix(in srgb, var(--ui-primary) 15%, rgba(255, 255, 255, 0.9)),
			color-mix(in srgb, var(--ui-primary) 22%, rgba(255, 255, 255, 0.1))
		);

		container-type: size;
		display: flex;
		flex-direction: column;
		width: 100%;
		height: 100%;
		min-height: 0;
		color: var(--ui-text);
	}
	.log-header {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 16px;
		inline-size: 100%;
		max-inline-size: 920px;
		margin-inline: auto;
		padding: 18px clamp(16px, 3vw, 24px) 14px;
	}
	.log-heading {
		display: flex;
		align-items: center;
		gap: 12px;
		min-width: 0;
	}
	.log-heading__icon {
		display: grid;
		place-items: center;
		width: 40px;
		height: 40px;
		flex: none;
		border: 1px solid color-mix(in srgb, var(--ui-primary) 22%, transparent);
		border-radius: 12px;
		color: var(--ui-primary);
		background: color-mix(in srgb, var(--ui-primary) 12%, var(--_log-surface));
		box-shadow:
			0 6px 14px -8px color-mix(in srgb, var(--ui-primary) 34%, transparent),
			inset 0 1px 0 var(--ui-tile-rim, rgba(255, 255, 255, 0.72));
	}
	h2 {
		margin: 0;
		font-size: 15.5px;
		font-weight: 660;
		letter-spacing: -0.012em;
	}
	.log-heading p {
		margin: 3px 0 0;
		font-size: 12px;
		line-height: 1.5;
		color: var(--ui-muted);
	}
	.log-count {
		flex: none;
		padding: 4px 11px;
		border: 1px solid color-mix(in srgb, var(--ui-primary) 20%, transparent);
		border-radius: 999px;
		background: color-mix(in srgb, var(--ui-primary) 10%, transparent);
		font-size: 11.5px;
		font-weight: 600;
		font-variant-numeric: tabular-nums;
		color: var(--ui-primary);
	}
	.log-toolbar {
		inline-size: 100%;
		max-inline-size: 920px;
		margin-inline: auto;
		padding: 0 clamp(16px, 3vw, 24px) 14px;
		--ui-control-height: 36px;
		--ui-button-height: 36px;
		--ui-select-height: 36px;
		--ui-select-background: var(--_log-surface);
		--ui-select-border: var(--_log-edge);
	}
	.log-toolbar :deep([data-ui='input']) {
		border-radius: 999px;
		background: var(--_log-surface);
		border-color: var(--_log-edge);
		box-shadow: 0 2px 8px -4px light-dark(rgba(48, 36, 84, 0.1), rgba(0, 0, 0, 0.32));
	}
	.log-toolbar :deep([data-ui='select']) {
		min-inline-size: 112px;
	}
	.log-results {
		flex: 1;
		min-height: 0;
		overscroll-behavior: contain;
		border-top: 0;
		background: transparent;
	}
	.log-list {
		position: relative;
		inline-size: 100%;
		max-inline-size: 920px;
		margin: 0 auto;
		padding: 12px clamp(16px, 3vw, 24px) 22px;
		list-style: none;
		display: flex;
		flex-direction: column;
		gap: 8px;
	}
	@container (max-width: 480px) {
		.log-header {
			padding: 12px 14px 10px;
			gap: 8px;
		}
		.log-heading__icon {
			display: none;
		}
		.log-toolbar {
			--ui-toolbar-content-basis: 0px;
			flex-wrap: nowrap;
			padding: 0 14px 10px;
			gap: 8px;
		}
		.log-toolbar :deep([data-ui='select']) {
			--ui-control-padding-inline: 11px;
			min-inline-size: 0;
			width: 98px;
		}
		.log-list {
			padding: 10px 12px 16px;
			gap: 7px;
		}
	}
	@container (max-height: 240px) {
		.log-header {
			padding-block: 6px;
		}
		.log-heading p,
		.log-heading__icon {
			display: none;
		}
		.log-toolbar {
			padding-block-end: 6px;
		}
	}
</style>
