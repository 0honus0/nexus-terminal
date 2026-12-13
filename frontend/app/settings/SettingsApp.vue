<script setup lang="ts">
	import {
		Check,
		Globe,
		Keyboard,
		Monitor,
		Moon,
		PanelTop,
		Palette,
		Image,
		SlidersHorizontal,
		Sparkles,
		Sun,
	} from '@lucide/vue';
	import { usePreferredReducedMotion } from '@vueuse/core';
	import { computed, onScopeDispose, useId, watch } from 'vue';
	import { Translation, useI18n } from 'vue-i18n';
	import type { AuthApi } from '../../platform/auth/auth-api.js';
	import type { LogApi } from '../../platform/log/log-api.js';
	import {
		UiButton,
		UiFormRow,
		UiInput,
		UiSection,
		UiSelect,
		UiSlider,
		UiSwitch,
	} from '../../ui/ui-components-api.js';
	import { useUiThemes } from '../../ui/ui-theme-api.js';
	import {
		AnimationSpeedSchema,
		DefaultWindowThemeColor,
		TitlebarSizeSchema,
		type DesktopWallpaper,
	} from './settings-types.js';
	import type { SettingsPreferencesApi } from './settings-preferences-api.js';
	import SettingsAccount from './SettingsAccount.vue';

	const { auth, preferences, log, minimized } = defineProps<{
		signingOut: boolean;
		minimized: boolean;
		auth: AuthApi;
		preferences: SettingsPreferencesApi;
		log: Pick<LogApi, 'report'>;
	}>();
	const emit = defineEmits<{ logout: [] }>();
	const previewSpeed = defineModel<number>('previewSpeed');
	const state = preferences.value;
	const reducedMotion = usePreferredReducedMotion();
	const motionEnabled = computed(() => state.value.motionEffects && reducedMotion.value !== 'reduce');
	const { t, n } = useI18n({ useScope: 'global' });
	const titlebarControls = [
		{ field: 'windowTitlebarSize', label: 'desktop.windowTitlebarLabel', icon: Monitor },
		{ field: 'dialogTitlebarSize', label: 'desktop.dialogTitlebarLabel', icon: PanelTop },
	] as const;
	const titlebarSizes = computed(() =>
		TitlebarSizeSchema.options.map((value) => ({ value, label: t('desktop.titlebarSizes.' + value) })),
	);
	const windowThemeColorParts = computed(() => ({
		application: t('desktop.chromeApp'),
		color: t('desktop.titlebarColor'),
	}));
	const themeApi = useUiThemes();
	const speedLabel = useId();
	const languages = computed(() =>
		['en', 'zh'].map((value) => ({ value, label: t('desktop.languageNames.' + value) })),
	);

	const themes = [
		{ value: 'light', icon: Sun },
		{ value: 'dark', icon: Moon },
		{ value: 'system', icon: Monitor },
	] as const;
	const wallpapers: readonly DesktopWallpaper[] = ['silk', 'grid', 'dunes', 'minimal'];
	const themeOptions = computed(() => {
		const options = [
			{ value: 'builtin', label: t('desktop.builtinTheme') },
			...themeApi.themes.value.map(({ id, label }) => ({ value: id, label })),
		];
		if (state.value.themeId && !options.some(({ value }) => value === state.value.themeId))
			options.push({ value: state.value.themeId, label: t('desktop.unavailableTheme') });
		return options;
	});
	watch([motionEnabled, () => minimized], ([enabled, hidden]) => {
		if (!enabled || hidden) previewSpeed.value = undefined;
	});
	onScopeDispose(() => {
		previewSpeed.value = undefined;
	});

	function previewAnimationSpeed(value: number): void {
		if (motionEnabled.value && !minimized) previewSpeed.value = value;
	}

	function saveAnimationSpeed(animationSpeed: number): void {
		if (motionEnabled.value && !minimized && animationSpeed !== state.value.animationSpeed)
			preferences.update({ animationSpeed });
		previewSpeed.value = undefined;
	}

	async function selectTheme(value: string | undefined): Promise<void> {
		if (!value) return;
		try {
			await themeApi.selectTheme(value === 'builtin' ? '' : value);
		} catch {
			log.report({ source: 'settings', level: 'error', code: 'UI_THEME_SELECT_FAILED', userVisible: true });
		}
	}
</script>

<template>
	<div class="settings-app">
		<UiSection class="settings-card" :title="t('desktop.appearance.title')" :icon="Palette">
			<UiSelect
				:model-value="state.themeId || 'builtin'"
				:options="themeOptions"
				:aria-label="t('desktop.themeSource')"
				@update:model-value="selectTheme"
			/>
			<div class="theme-options">
				<button
					v-for="{ value, icon } in themes"
					:key="value"
					class="theme-option"
					type="button"
					:aria-pressed="state.theme === value"
					:data-theme-option="value"
					@click="preferences.update({ theme: value })"
				>
					<span class="theme-sample" aria-hidden="true">
						<span
							v-for="mode in value === 'system' ? ['light', 'dark'] : [value]"
							:key="mode"
							class="theme-sample__window"
							:data-mode="mode"
						>
							<span class="theme-sample__titlebar" />
							<span class="theme-sample__sidebar" />
							<span class="theme-sample__content"><i /><i /><i /></span>
						</span>
					</span>
					<span v-if="state.theme === value" class="settings-choice-check" aria-hidden="true"
						><Check :size="12"
					/></span>
					<span class="theme-option__label"
						><component :is="icon" :size="14" />{{ t('desktop.appearance.' + value) }}</span
					>
				</button>
			</div>
			<div class="wallpaper-group">
				<div class="wallpaper-group__heading">
					<Image :size="14" aria-hidden="true" />
					<span>{{ t('desktop.appearance.wallpaper') }}</span>
				</div>
				<div class="wallpaper-options">
					<button
						v-for="preset in wallpapers"
						:key="preset"
						class="wallpaper-option"
						type="button"
						:aria-pressed="state.wallpaper === preset"
						:data-wallpaper-option="preset"
						@click="preferences.update({ wallpaper: preset })"
					>
						<span class="wallpaper-sample" :class="'wallpaper-sample--' + preset" aria-hidden="true" />
						<span v-if="state.wallpaper === preset" class="settings-choice-check" aria-hidden="true"
							><Check :size="12"
						/></span>
						<span class="wallpaper-option__label">{{ t('desktop.appearance.wallpapers.' + preset) }}</span>
					</button>
				</div>
			</div>
		</UiSection>

		<UiSection class="settings-card" :title="t('desktop.animationTitle')" :icon="Sparkles">
			<UiFormRow
				:label="t('desktop.motionEffects')"
				:description="reducedMotion === 'reduce' ? t('desktop.systemReducedMotion') : undefined"
				v-slot="field"
			>
				<UiSwitch
					:id="field.id"
					:aria-describedby="field.describedby"
					:aria-label="t('desktop.motionEffects')"
					:model-value="state.motionEffects"
					@update:model-value="(motionEffects) => preferences.update({ motionEffects })"
				/>
			</UiFormRow>
			<div class="animation-speed" :class="{ 'is-disabled': !motionEnabled }">
				<div class="animation-speed__heading">
					<span :id="speedLabel">{{ t('desktop.animationSpeed') }}</span>
					<output>{{ n(previewSpeed ?? state.animationSpeed) }}×</output>
				</div>
				<UiSlider
					:model-value="previewSpeed ?? state.animationSpeed"
					:min="AnimationSpeedSchema.minValue!"
					:max="AnimationSpeedSchema.maxValue!"
					:step="0.1"
					:disabled="!motionEnabled"
					:aria-labelledby="speedLabel"
					:aria-valuetext="
						t('desktop.animationSpeedValue', { speed: n(previewSpeed ?? state.animationSpeed) })
					"
					@update:model-value="previewAnimationSpeed"
					@cancel="previewSpeed = undefined"
					@commit="saveAnimationSpeed"
				/>
				<div class="animation-speed__scale" aria-hidden="true">
					<span>{{ t('desktop.animationSlower') }}</span><span>{{ t('desktop.animationFaster') }}</span>
				</div>
			</div>
		</UiSection>

		<UiSection class="settings-card" :title="t('desktop.general')" :icon="SlidersHorizontal">
			<div class="settings-rows">
				<template v-for="control in titlebarControls" :key="control.field">
					<UiFormRow
						class="settings-compact-control"
						:label="t(control.label)"
						:icon="control.icon"
						v-slot="field"
					>
						<UiSelect
							:id="field.id"
							:aria-describedby="field.describedby"
							:aria-label="t('desktop.' + control.field)"
							text-align="center"
							appearance="filled"
							:model-value="state[control.field]"
							:options="titlebarSizes"
							@update:model-value="
								(value) => {
									const size = TitlebarSizeSchema.safeParse(value);
									if (size.success) preferences.update({ [control.field]: size.data });
								}
							"
						/>
					</UiFormRow>
					<div class="settings-row-divider" aria-hidden="true" />
				</template>
				<UiFormRow
					class="settings-compact-control"
					:label="t('desktop.windowThemeColor', windowThemeColorParts)"
					:icon="Palette"
				>
					<template #label>
						<Translation keypath="desktop.windowThemeColor" scope="global" tag="span">
							<template #application>
								<span class="window-theme-color-label-part">{{
									windowThemeColorParts.application
								}}</span>
							</template>
							<template #color>
								<wbr />
								<span class="window-theme-color-label-part">{{ windowThemeColorParts.color }}</span>
							</template>
						</Translation>
					</template>
					<template #default="field">
						<div class="window-theme-color">
							<UiInput
								:id="field.id"
								density="compact"
								type="color"
								:model-value="state.windowThemeColor ?? DefaultWindowThemeColor"
								@change="
									preferences.update({ windowThemeColor: ($event.target as HTMLInputElement).value })
								"
							/>
							<UiButton
								density="compact"
								:disabled="!state.windowThemeColor"
								@click="preferences.update({ windowThemeColor: null })"
							>
								{{ t('desktop.resetWindowThemeColor') }}
							</UiButton>
						</div>
					</template>
				</UiFormRow>
				<div class="settings-row-divider" aria-hidden="true" />
				<UiFormRow
					class="settings-compact-control"
					:label="t('desktop.escapeActionLabel')"
					:icon="Keyboard"
					v-slot="field"
				>
					<UiSelect
						:id="field.id"
						:aria-describedby="field.describedby"
						:model-value="state.escapeAction"
						:aria-label="t('desktop.escapeAction')"
						text-align="center"
						appearance="filled"
						:options="[
							{ value: 'minimize', label: t('desktop.minimize') },
							{ value: 'close', label: t('desktop.escapeClose') },
						]"
						@update:model-value="
							(escapeAction) =>
								(escapeAction === 'close' || escapeAction === 'minimize') &&
								preferences.update({ escapeAction })
						"
					/>
				</UiFormRow>
				<div class="settings-row-divider" aria-hidden="true" />
				<UiFormRow class="settings-compact-control" :label="t('language')" :icon="Globe" v-slot="field">
					<UiSelect
						:id="field.id"
						:aria-describedby="field.describedby"
						:model-value="state.locale"
						:options="languages"
						:aria-label="t('language')"
						text-align="center"
						appearance="filled"
						@update:model-value="
							(locale) => (locale === 'zh' || locale === 'en') && preferences.update({ locale })
						"
					/>
				</UiFormRow>
			</div>
		</UiSection>

		<SettingsAccount
			class="settings-account"
			:auth="auth"
			:log="log"
			:signing-out="signingOut"
			:minimized="minimized"
			@logout="emit('logout')"
		/>
	</div>
</template>

<style scoped>
	.settings-app {
		container-type: inline-size;
		max-width: 780px;
		padding: clamp(16px, 3vw, 26px);
		margin: auto;
		display: grid;
		gap: 14px;
	}
	.settings-card,
	.settings-account {
		--settings-card-inline: 20px;
		--settings-control-column: 150px;
	}
	.settings-card {
		--settings-card-bottom: 18px;
		--ui-section-title-size: 16px;
		--ui-layout-gap: 12px;
		--ui-section-icon-color: var(--ui-primary);

		padding: 0 var(--settings-card-inline) var(--settings-card-bottom);
		border: 1px solid color-mix(in srgb, var(--ui-border) 78%, transparent);
		border-radius: 16px;
		background: color-mix(in srgb, var(--ui-surface) 92%, transparent);
		box-shadow: 0 2px 10px color-mix(in srgb, #241b35 4%, transparent);
	}
	.settings-card :deep([data-ui-part='section-header']) {
		margin-inline: calc(-1 * var(--settings-card-inline));
		padding: 10px var(--settings-card-inline);
		border-block-end: 1px solid var(--ui-border);
		border-radius: 15px 15px 0 0;
		background: color-mix(in srgb, var(--ui-muted) 4%, var(--ui-surface));
	}
	.settings-card :deep([data-ui-part='section-heading'] h2) {
		font-weight: 520;
	}
	.settings-card :deep([data-ui-part='section-heading'] h2 > svg) {
		box-sizing: content-box;
		padding: 6px;
		border-radius: 8px;
		background: color-mix(in srgb, var(--ui-primary) 12%, transparent);
	}
	.settings-rows {
		display: grid;
		gap: 12px;
	}
	.settings-row-divider {
		height: 1px;
		background: color-mix(in srgb, var(--ui-border) 55%, transparent);
	}
	.settings-compact-control {
		--ui-form-control-width: 100%;
		--ui-control-gap: 6px;
		display: grid;
		grid-template-columns: minmax(0, 1fr) var(--settings-control-column);
		gap: 12px;
	}
	.settings-compact-control :deep(label) {
		text-wrap: balance;
	}
	.settings-compact-control :deep(label > svg) {
		flex: none;
	}
	.settings-compact-control :deep([data-ui-part='form-row-control']) {
		margin-inline-start: 0;
	}
	.window-theme-color-label-part {
		display: inline-block;
		white-space: nowrap;
	}
	.window-theme-color {
		--ui-control-height-compact: var(--ui-control-height-default);
		--ui-control-padding-inline: 6px;
		display: grid;
		grid-template-columns: minmax(34px, 1fr) minmax(0, max-content);
		inline-size: 100%;
		align-items: center;
		gap: 8px;
	}
	.window-theme-color :deep(input) {
		cursor: pointer;
	}
	.window-theme-color :deep(button) {
		--ui-button-padding-inline: 8px;
		white-space: normal;
		text-wrap: balance;
	}
	p {
		color: var(--ui-muted);
		font-size: 13px;
		line-height: 1.7;
	}
	.theme-options {
		display: grid;
		grid-template-columns: repeat(3, minmax(0, 1fr));
		gap: 10px;
	}
	.theme-option {
		padding: 8px;
		border: 1px solid color-mix(in srgb, var(--ui-border) 82%, transparent);
		border-radius: 13px;
		background: var(--ui-background);
		color: var(--ui-text);
		cursor: pointer;
		transition:
			border-color var(--ui-motion-duration, 140ms) ease,
			box-shadow var(--ui-motion-duration, 140ms) ease;
	}
	.theme-option:hover {
		border-color: color-mix(in srgb, var(--ui-primary) 45%, var(--ui-border));
	}
	.theme-option[aria-pressed='true'] {
		border-color: var(--ui-primary);
		box-shadow: 0 0 0 2px color-mix(in srgb, var(--ui-primary) 16%, transparent);
	}
	.theme-option,
	.wallpaper-option {
		position: relative;
		min-width: 0;
	}
	.settings-choice-check {
		position: absolute;
		inset: 5px 5px auto auto;
		display: grid;
		place-items: center;
		width: 17px;
		height: 17px;
		border: 1px solid var(--ui-surface);
		border-radius: 50%;
		background: var(--ui-primary);
		color: var(--ui-primary-text);
	}
	.theme-sample {
		display: block;
		position: relative;
		height: 58px;
		border-radius: 6px;
		overflow: hidden;
	}
	.theme-sample__window {
		position: absolute;
		inset: 0;
		display: grid;
		grid-template: 9px 1fr / 25% 1fr;
		border: 1px solid light-dark(#d4cedf, #454052);
		border-radius: inherit;
		overflow: hidden;
		background: light-dark(#faf9fc, #24212c);
		color-scheme: light;
	}
	.theme-sample__window[data-mode='dark'] {
		color-scheme: dark;
	}
	.theme-sample__window + .theme-sample__window {
		clip-path: inset(0 0 0 50%);
	}
	.theme-sample__titlebar {
		grid-column: 1 / -1;
		background: light-dark(#e2deeb, #494353);
	}
	.theme-sample__sidebar {
		background: light-dark(#eeeaf4, #373242);
	}
	.theme-sample__content {
		display: grid;
		align-content: center;
		gap: 4px;
		padding-inline: 12%;
	}
	.theme-sample__content i {
		height: 3px;
		border-radius: 3px;
		background: light-dark(#d5cfdf, #554f62);
	}
	.theme-sample__content i:first-child {
		width: 60%;
		background: light-dark(#8870ab, #bba2d9);
	}
	.theme-sample__content i:last-child {
		width: 78%;
	}
	.theme-option__label {
		display: flex;
		justify-content: center;
		gap: 6px;
		align-items: center;
		padding: 9px 0 2px;
		font-size: 12px;
		font-weight: 500;
	}
	.wallpaper-group {
		padding-top: 12px;
		border-top: 1px solid color-mix(in srgb, var(--ui-border) 55%, transparent);
		display: grid;
		gap: 10px;
	}
	.wallpaper-group__heading {
		display: flex;
		align-items: center;
		gap: 6px;
		font-size: 12.5px;
		font-weight: 550;
		color: var(--ui-muted);
	}
	.wallpaper-options {
		display: grid;
		grid-template-columns: repeat(4, minmax(0, 1fr));
		gap: 10px;
	}
	.wallpaper-option {
		display: flex;
		flex-direction: column;
		gap: 7px;
		padding: 6px;
		border: 1px solid color-mix(in srgb, var(--ui-border) 82%, transparent);
		border-radius: 12px;
		background: var(--ui-background);
		color: var(--ui-text);
		cursor: pointer;
		transition:
			border-color var(--ui-motion-duration, 140ms) ease,
			box-shadow var(--ui-motion-duration, 140ms) ease;
	}
	.wallpaper-option:hover {
		border-color: color-mix(in srgb, var(--ui-primary) 45%, var(--ui-border));
	}
	.wallpaper-option[aria-pressed='true'] {
		border-color: var(--ui-primary);
		box-shadow: 0 0 0 2px color-mix(in srgb, var(--ui-primary) 16%, transparent);
	}
	.wallpaper-sample {
		display: block;
		width: 100%;
		height: 44px;
		border-radius: 7px;
		border: 1px solid color-mix(in srgb, var(--ui-border) 45%, transparent);
	}
	.wallpaper-sample--silk {
		background: var(--ui-wallpaper-silk);
	}
	.wallpaper-sample--grid {
		background: var(--ui-wallpaper-grid);
		background-size:
			10px 10px,
			cover,
			cover,
			cover;
	}
	.wallpaper-sample--dunes {
		background: var(--ui-wallpaper-dunes);
		background-size: cover;
	}
	.wallpaper-sample--minimal {
		background: var(--ui-wallpaper-minimal);
	}
	.wallpaper-option__label {
		font-size: 11.5px;
		align-self: center;
		font-weight: 500;
		text-align: center;
		line-height: 1.25;
		padding-bottom: 1px;
	}
	.animation-speed {
		margin-top: 16px;
		padding-top: 14px;
		border-top: 1px solid color-mix(in srgb, var(--ui-border) 55%, transparent);
	}
	.animation-speed.is-disabled {
		opacity: 0.5;
	}
	.animation-speed__heading,
	.animation-speed__scale {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
	}
	.animation-speed__heading {
		color: var(--ui-text);
		font-size: 13px;
		font-weight: 500;
	}
	.animation-speed__heading output {
		color: var(--ui-primary);
		font-weight: 600;
		font-variant-numeric: tabular-nums;
	}
	.animation-speed__scale {
		color: var(--ui-muted);
		font-size: 11px;
	}
	@container (max-width: 460px) {
		.settings-card,
		.settings-account {
			--settings-card-inline: 15px;
			--settings-control-column: clamp(min(128px, 50%), 44%, 140px);
		}
		.settings-card {
			--settings-card-bottom: 14px;
		}
		.settings-rows {
			--ui-select-center-inset: 18px;
			gap: 8px;
		}
		.settings-compact-control {
			--ui-control-padding-inline: 6px;
			gap: 8px;
		}
		.settings-compact-control :deep(label) {
			gap: 6px;
			font-size: 13px;
		}
		.window-theme-color {
			gap: 6px;
		}
		.theme-options {
			gap: 8px;
		}
		.theme-option__label > svg {
			display: none;
		}
		.theme-sample {
			height: 40px;
		}
		.wallpaper-options {
			grid-template-columns: repeat(2, minmax(0, 1fr));
		}
	}
</style>
