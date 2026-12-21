<script setup lang="ts">
	import { ChevronDown } from '@lucide/vue';
	import { computed, ref } from 'vue';
	import { useDismissLayer } from '../../ui/interaction/ui-dismiss-layer-api.js';
	import { UiBadge, vSelectableAction } from '../../ui/components/ui-components-api.js';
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
		border-radius: 14px;
		background: light-dark(rgba(255, 255, 255, 0.8), rgba(32, 29, 46, 0.78));
		box-shadow:
			0 6px 18px -10px light-dark(rgba(48, 36, 84, 0.12), rgba(0, 0, 0, 0.44)),
			0 1px 2px light-dark(rgba(48, 36, 84, 0.04), rgba(0, 0, 0, 0.2)),
			inset 0 1px 0 var(--ui-tile-rim, rgba(255, 255, 255, 0.85)),
			inset 0 0 0 1px color-mix(in srgb, var(--log-accent) 16%, var(--ui-border));
		overflow: hidden;
		transition:
			background-color var(--ui-motion-duration, 140ms) ease,
			box-shadow var(--ui-motion-duration, 140ms) ease;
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
	summary {
		position: relative;
		padding: 12px 14px 12px 18px;
		list-style: none;
		cursor: pointer;
		transition: background-color var(--ui-motion-duration, 140ms) ease;
	}
	summary::before {
		content: '';
		position: absolute;
		inset-block: 11px;
		inset-inline-start: 6px;
		width: 3px;
		border-radius: 999px;
		background: color-mix(in srgb, var(--log-accent) 76%, transparent);
	}
	summary:hover,
	details[open] summary {
		background-color: color-mix(in srgb, var(--log-accent) 5.5%, transparent);
	}
	summary::-webkit-details-marker {
		display: none;
	}
	summary:focus-visible {
		outline: 2px solid var(--log-accent);
		outline-offset: -2px;
		border-radius: 14px;
	}
	.log-row__meta {
		display: flex;
		align-items: center;
		gap: 8px;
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
		font-weight: 520;
	}
	time {
		flex: none;
		color: var(--ui-muted);
		font-size: 11.5px;
		font-variant-numeric: tabular-nums;
	}
	.log-row__message {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
		margin-top: 6px;
		font-size: 13.5px;
		font-weight: 500;
		line-height: 1.55;
		overflow-wrap: anywhere;
	}
	.log-row__disclosure {
		display: grid;
		place-items: center;
		flex: none;
		width: 24px;
		height: 24px;
		border-radius: 999px;
		color: var(--ui-muted);
		transition:
			background-color var(--ui-motion-duration, 140ms) ease,
			color var(--ui-motion-duration, 140ms) ease;
	}
	.log-row__disclosure svg {
		transition: transform var(--ui-motion-duration, 140ms) ease;
	}
	summary:hover .log-row__disclosure,
	details[open] .log-row__disclosure {
		background: color-mix(in srgb, var(--log-accent) 12%, transparent);
		color: var(--log-accent);
	}
	details[open] .log-row__disclosure svg {
		transform: rotate(180deg);
	}
	.log-details {
		display: grid;
		gap: 10px;
		margin: 0 14px 13px 18px;
		padding: 12px 14px;
		border: 1px solid color-mix(in srgb, var(--log-accent) 16%, transparent);
		border-radius: 11px;
		background: light-dark(
			color-mix(in srgb, var(--log-accent) 4%, rgba(255, 255, 255, 0.72)),
			color-mix(in srgb, var(--log-accent) 8%, rgba(24, 21, 34, 0.72))
		);
		font-size: 12px;
		line-height: 1.6;
	}
	.log-details > div {
		display: grid;
		grid-template-columns: 84px minmax(0, 1fr);
		align-items: baseline;
		gap: 10px;
	}
	dt {
		color: var(--ui-muted);
		font-weight: 540;
	}
	dd {
		margin: 0;
		overflow-wrap: anywhere;
		font-size: 12.5px;
	}
	.log-details__event {
		font-family: var(--ui-font-mono, ui-monospace, monospace);
		font-size: 12px;
		font-weight: 540;
	}
	pre {
		margin: 0;
		padding: 8px 10px;
		border-radius: 8px;
		background: light-dark(rgba(48, 36, 84, 0.045), rgba(0, 0, 0, 0.24));
		white-space: pre-wrap;
		font: inherit;
		font-family: var(--ui-font-mono, ui-monospace, monospace);
		font-size: 11.5px;
		line-height: 1.5;
	}
	@container (max-width: 480px) {
		.log-details > div {
			grid-template-columns: minmax(0, 1fr);
			gap: 2px;
		}
	}
</style>
