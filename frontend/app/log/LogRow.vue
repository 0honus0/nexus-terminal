<script setup lang="ts">
	import { ChevronDown } from '@lucide/vue';
	import { computed, ref } from 'vue';
	import { useDismissLayer } from '../../ui/ui-dismiss-layer-api.js';
	import { UiBadge, vSelectableAction } from '../../ui/ui-components-api.js';
	import type { LogRecord } from '../../platform/log/log-api.js';

	const { entry } = defineProps<{
		entry: Readonly<LogRecord>;
		message: string;
		timeFormat: Intl.DateTimeFormat;
		labels: {
			details: string;
			event: string;
			source: string;
			plugin: string;
			correlation: string;
			params: string;
			levels: Readonly<Partial<Record<LogRecord['level'], string>>>;
		};
	}>();
	const expanded = ref(false);
	useDismissLayer(
		() => expanded.value,
		() => {
			expanded.value = false;
			return true;
		},
	);
	const tone = computed(() => {
		const severity = entry.level;
		if (severity === 'fatal' || severity === 'error') return 'danger';
		if (severity === 'warn') return 'warning';
		return severity === 'info' ? 'primary' : 'neutral';
	});
</script>

<template>
	<li class="log-row" :data-tone="tone">
		<details :open="expanded" @toggle="expanded = ($event.currentTarget as HTMLDetailsElement).open">
			<!-- Register the dismiss layer on activation; native toggle runs in a later task. -->
			<summary
				v-selectable-action
				:aria-label="`${labels.details}: ${message}`"
				@click.prevent="expanded = !expanded"
			>
				<div class="log-row__meta">
					<UiBadge :tone="tone" dot>{{ labels.levels[entry.level] }}</UiBadge><span
						class="log-source"
						:title="entry.source"
						>{{ entry.source }}</span
					><time :datetime="new Date(entry.time).toISOString()">{{ timeFormat.format(entry.time) }}</time>
				</div>
				<div class="log-row__message">
					<span>{{ message }}</span><span class="log-row__disclosure" aria-hidden="true"
						><ChevronDown :size="15"
					/></span>
				</div>
			</summary>
			<dl class="log-details" data-ui-selection="text">
				<div>
					<dt>{{ labels.event }}</dt>
					<dd class="log-details__event">{{ entry.code }}</dd>
				</div>
				<div>
					<dt>{{ labels.source }}</dt>
					<dd>{{ entry.source }}</dd>
				</div>
				<div v-if="entry.pluginId">
					<dt>{{ labels.plugin }}</dt>
					<dd>{{ entry.pluginId }}</dd>
				</div>
				<div v-if="entry.correlationId">
					<dt>{{ labels.correlation }}</dt>
					<dd>{{ entry.correlationId }}</dd>
				</div>
				<div v-if="entry.params">
					<dt>{{ labels.params }}</dt>
					<dd>
						<pre>{{ JSON.stringify(entry.params, null, 2) }}</pre>
					</dd>
				</div>
			</dl>
		</details>
	</li>
</template>

<style scoped>
	.log-row {
		--log-accent: var(--ui-muted);
		border-bottom: 1px solid color-mix(in srgb, var(--ui-border) 78%, var(--ui-surface));
	}
	.log-row[data-tone='primary'] {
		--log-accent: var(--ui-primary);
	}
	.log-row[data-tone='warning'] {
		--log-accent: var(--ui-warning);
	}
	.log-row[data-tone='danger'] {
		--log-accent: var(--ui-danger);
	}
	.log-row:last-child {
		border-bottom: 0;
	}
	summary {
		position: relative;
		padding-block: 12px;
		padding-inline: 17px 12px;
		border-radius: 7px;
		list-style: none;
		cursor: pointer;
	}
	summary::before {
		content: '';
		position: absolute;
		inset-block: 14px;
		inset-inline-start: 0;
		width: 2px;
		border-radius: 2px;
		background: color-mix(in srgb, var(--log-accent) 68%, transparent);
	}
	summary:hover,
	details[open] summary {
		background-color: color-mix(in srgb, var(--log-accent) 5%, var(--ui-surface));
	}
	summary::-webkit-details-marker {
		display: none;
	}
	summary:focus-visible {
		outline: 2px solid var(--ui-primary);
		outline-offset: -2px;
		border-radius: 8px;
	}
	.log-row__meta {
		display: flex;
		align-items: center;
		gap: 10px;
		min-width: 0;
	}
	.log-source {
		flex: 1;
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
		color: var(--ui-muted);
		font-size: 12px;
	}
	time {
		flex: none;
		color: var(--ui-muted);
		font-size: 11px;
		font-variant-numeric: tabular-nums;
	}
	.log-row__message {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 16px;
		margin-top: 6px;
		font-size: 13px;
		line-height: 1.7;
		overflow-wrap: anywhere;
	}
	.log-row__disclosure {
		display: grid;
		place-items: center;
		flex: none;
		width: 24px;
		height: 24px;
		border-radius: 6px;
		color: var(--ui-muted);
	}
	summary:hover .log-row__disclosure,
	details[open] .log-row__disclosure {
		background: color-mix(in srgb, var(--log-accent) 9%, transparent);
	}
	details[open] .log-row__disclosure svg {
		transform: rotate(180deg);
	}
	.log-details {
		display: grid;
		gap: 12px;
		margin: 6px 12px 12px 17px;
		padding: 14px;
		border: 1px solid var(--ui-border);
		border-radius: 8px;
		background: var(--ui-surface);
		font-size: 12px;
		line-height: 1.6;
	}
	.log-details > div {
		display: grid;
		grid-template-columns: 90px minmax(0, 1fr);
		align-items: baseline;
		gap: 10px;
	}
	dt {
		color: var(--ui-muted);
	}
	dd {
		margin: 0;
		overflow-wrap: anywhere;
		font-size: 13px;
	}
	.log-details__event {
		font-weight: 450;
	}
	pre {
		margin: 0;
		white-space: pre-wrap;
		font: inherit;
		font-family: var(--ui-font-mono, ui-monospace, monospace);
		font-size: 12px;
	}
	@container (max-width: 480px) {
		.log-details > div {
			grid-template-columns: minmax(0, 1fr);
			gap: 3px;
		}
	}
</style>
