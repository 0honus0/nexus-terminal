<script setup lang="ts">
	import {
		Check,
		ChevronDown,
		ChevronUp,
		Keyboard,
		LockKeyhole,
		Monitor,
		Moon,
		PanelTop,
		RotateCcw,
		Sun,
		Terminal,
	} from '@lucide/vue';
	import { usePreferredReducedMotion } from '@vueuse/core';
	import { computed, onScopeDispose, ref, useId, useTemplateRef, watch } from 'vue';
	import { useI18n } from 'vue-i18n';
	import type { AuthApi } from '../../platform/auth/auth-api.js';
	import type { LogApi } from '../../platform/log/log-api.js';
	import { UiButton, UiFormRow, UiScrollArea, UiSelect, UiSlider, UiSwitch } from '../../ui/ui-components-api.js';
	import { finishUiMotion, useUiMotion } from '../../ui/ui-motion-api.js';
	import { useUiThemes } from '../../ui/ui-theme-api.js';
	import {
		AnimationSpeedSchema,
		DefaultWindowThemeColor,
		DesktopWallpaperSchema,
		TitlebarSizeSchema,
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
	const { t, n } = useI18n({ useScope: 'global' });
	const modules = [
		{ id: 'interface', title: 'settings.interfaceTitle', icon: Monitor },
		{ id: 'window', title: 'settings.windowActions', icon: PanelTop },
		{ id: 'account', title: 'settings.account', icon: LockKeyhole },
	] as const;
	const openModule = ref<(typeof modules)[number]['id'] | null>('interface');
	const id = useId();
	const speedLabel = useId();
	const reducedMotion = usePreferredReducedMotion();
	const motionEnabled = computed(() => state.value.motionEffects && reducedMotion.value !== 'reduce');
	const previewEnabled = computed(() => motionEnabled.value && !minimized && openModule.value === 'window');
	const { play } = useUiMotion();
	const trial = useTemplateRef<HTMLElement[]>('trial');
	const colorInputs = useTemplateRef<HTMLInputElement[]>('colorInput');
	const titlebarControls = [
		{ field: 'windowTitlebarSize', label: 'settings.windowTitlebarLabel', icon: Monitor },
		{ field: 'dialogTitlebarSize', label: 'settings.dialogTitlebarLabel', icon: PanelTop },
	] as const;
	const titlebarSizes = computed(() =>
		TitlebarSizeSchema.options.map((value) => ({ value, label: t('settings.titlebarSizes.' + value) })),
	);
	const languages = computed(() =>
		['en', 'zh'].map((value) => ({ value, label: t('settings.languageNames.' + value) })),
	);
	const themes = [
		{ value: 'light', icon: Sun },
		{ value: 'dark', icon: Moon },
		{ value: 'system', icon: Monitor },
	] as const;
	const wallpaperOptions = computed(() =>
		DesktopWallpaperSchema.options.map((value) => ({ value, label: t('settings.appearance.wallpapers.' + value) })),
	);
	const windowColor = computed(() => state.value.windowThemeColor ?? DefaultWindowThemeColor);
	const themeApi = useUiThemes();
	const themeOptions = computed(() => {
		const options = [
			{ value: 'builtin', label: t('settings.builtinTheme') },
			...themeApi.themes.value.map(({ id, label }) => ({ value: id, label })),
		];
		if (state.value.themeId && !options.some(({ value }) => value === state.value.themeId))
			options.push({ value: state.value.themeId, label: t('settings.unavailableTheme') });
		return options;
	});
	watch(previewEnabled, (enabled) => {
		if (enabled) return;
		previewSpeed.value = undefined;
		if (trial.value?.[0]) finishUiMotion(trial.value[0]);
	});
	onScopeDispose(() => {
		previewSpeed.value = undefined;
	});

	function playPreview(): void {
		const target = trial.value?.[0];
		if (!target || !previewEnabled.value) return;
		finishUiMotion(target);
		play(
			target,
			[
				{ opacity: 0, scale: '0.72' },
				{ opacity: 1, scale: '1' },
				{ opacity: 1, scale: '1' },
				{ opacity: 0, scale: '0.84' },
			],
			1200,
		);
	}

	function previewAnimationSpeed(value: number): void {
		if (!previewEnabled.value) return;
		// 键盘操作先提交再通知值变化；拖回起点时也可能没有提交事件。
		// 已等于当前偏好的值不是预览，不能继续遮住后续订阅更新或失败回退。
		previewSpeed.value = value === state.value.animationSpeed ? undefined : value;
	}

	function saveAnimationSpeed(animationSpeed: number): void {
		if (previewEnabled.value && animationSpeed !== state.value.animationSpeed)
			preferences.update({ animationSpeed });
		previewSpeed.value = undefined;
	}

	function resetWindowColor(): void {
		colorInputs.value?.[0]?.focus({ preventScroll: true });
		preferences.update({ windowThemeColor: null });
	}

	function selectWallpaper(value: string | undefined): void {
		const wallpaper = DesktopWallpaperSchema.safeParse(value);
		if (wallpaper.success) preferences.update({ wallpaper: wallpaper.data });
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
	<UiScrollArea class="settings-scroll" role="region" :aria-label="t('settings.title')" tabindex="0">
		<div class="settings-app" :data-custom-theme="themeApi.state.value.activeThemeId || undefined">
			<div v-for="section in modules" :key="section.id" class="settings-module">
				<h2>
					<button
						:id="id + '-heading-' + section.id"
						class="settings-trigger"
						type="button"
						:data-settings-module="section.id"
						:data-ui-tooltip="t(section.title)"
						:aria-expanded="openModule === section.id"
						:aria-controls="id + '-panel-' + section.id"
						@click="openModule = openModule === section.id ? null : section.id"
					>
						<component :is="section.icon" :size="17" aria-hidden="true" />
						{{ t(section.title) }}
						<component
							:is="openModule === section.id ? ChevronUp : ChevronDown"
							:size="15"
							aria-hidden="true"
						/>
					</button>
				</h2>
				<div
					v-show="openModule === section.id"
					:id="id + '-panel-' + section.id"
					role="region"
					:aria-labelledby="id + '-heading-' + section.id"
					class="settings-panel"
				>
					<div v-if="section.id === 'interface' && openModule === section.id" class="settings-appearance">
						<div class="settings-source">
							<div class="settings-language">
								<UiSelect
									:model-value="state.locale"
									:options="languages"
									:aria-label="t('language')"
									appearance="filled"
									block
									@update:model-value="
										(locale) =>
											(locale === 'zh' || locale === 'en') && preferences.update({ locale })
									"
								/>
							</div>
							<span v-if="themeOptions.length === 1" class="settings-theme-source">{{
								t('settings.builtinTheme')
							}}</span>
							<div v-else class="settings-theme-picker">
								<UiSelect
									:model-value="state.themeId || 'builtin'"
									:options="themeOptions"
									:aria-label="t('settings.themeSource')"
									block
									@update:model-value="selectTheme"
								/>
							</div>
						</div>
						<div class="desktop-preview" :data-wallpaper="state.wallpaper" aria-hidden="true">
							<div class="preview-icons">
								<Terminal :size="16" /><Monitor :size="16" /><PanelTop :size="16" />
							</div>
							<div class="preview-terminal">
								<span>{{ t('settings.previewTerminal') }}</span>
								<bdi>{{ auth.state.value?.account?.username }} ~</bdi>
								<div><Terminal :size="12" /><i /></div>
								<i /><i />
							</div>
						</div>
						<div class="mode-field">
							<span>{{ t('settings.mode') }}</span>
							<div class="theme-options" role="group" :aria-label="t('settings.mode')">
								<button
									v-for="{ value, icon } in themes"
									:key="value"
									class="theme-option"
									type="button"
									:aria-pressed="state.theme === value"
									:data-theme-option="value"
									:data-ui-tooltip="t('settings.appearance.' + value)"
									@click="preferences.update({ theme: value })"
								>
									<component :is="icon" :size="17" aria-hidden="true" />
									{{ t('settings.appearance.' + value) }}
									<Check
										v-if="state.theme === value"
										class="settings-choice-check"
										:size="12"
										aria-hidden="true"
									/>
								</button>
							</div>
						</div>
						<div class="surface-options">
							<div>
								<label :for="id + '-wallpaper'">{{ t('settings.appearance.wallpaper') }}</label>
								<div class="wallpaper-picker">
									<span :data-wallpaper="state.wallpaper" aria-hidden="true" />
									<UiSelect
										:id="id + '-wallpaper'"
										:model-value="state.wallpaper"
										:options="wallpaperOptions"
										:aria-label="t('settings.appearance.wallpaper')"
										appearance="filled"
										block
										@update:model-value="selectWallpaper"
									/>
								</div>
							</div>
							<div>
								<label :for="id + '-color'">{{ t('settings.windowThemeColor') }}</label>
								<div class="window-theme-color">
									<label class="color-picker">
										<span :style="{ backgroundColor: windowColor }" aria-hidden="true" />
										{{ windowColor.toUpperCase() }}
										<input
											:id="id + '-color'"
											ref="colorInput"
											type="color"
											:value="windowColor"
											:aria-label="t('settings.windowThemeColor')"
											@change="
												preferences.update({
													windowThemeColor: ($event.target as HTMLInputElement).value,
												})
											"
										/>
									</label>
									<UiButton
										v-if="state.windowThemeColor"
										appearance="ghost"
										icon-only
										:aria-label="t('settings.resetWindowThemeColor')"
										@click="resetWindowColor"
									>
										<RotateCcw :size="14" aria-hidden="true" />
									</UiButton>
									<ChevronDown v-else :size="15" aria-hidden="true" />
								</div>
							</div>
						</div>
					</div>
					<div v-else-if="section.id === 'window' && openModule === section.id" class="settings-window">
						<div class="settings-rows">
							<UiFormRow
								class="settings-row"
								:label="t('settings.motionEffects')"
								:description="
									reducedMotion === 'reduce' ? t('settings.systemReducedMotion') : undefined
								"
								v-slot="field"
							>
								<UiSwitch
									:id="field.id"
									:aria-describedby="field.describedby"
									:aria-label="t('settings.motionEffects')"
									:model-value="state.motionEffects"
									@update:model-value="(motionEffects) => preferences.update({ motionEffects })"
								/>
							</UiFormRow>
							<div class="animation-speed" :class="{ 'is-disabled': !motionEnabled }">
								<span :id="speedLabel">{{ t('settings.animationSpeed') }}</span>
								<UiSlider
									:model-value="previewSpeed ?? state.animationSpeed"
									:min="AnimationSpeedSchema.minValue!"
									:max="AnimationSpeedSchema.maxValue!"
									:step="0.1"
									:disabled="!motionEnabled"
									:aria-labelledby="speedLabel"
									:aria-valuetext="
										t('settings.animationSpeedValue', {
											speed: n(previewSpeed ?? state.animationSpeed),
										})
									"
									@update:model-value="previewAnimationSpeed"
									@cancel="previewSpeed = undefined"
									@commit="saveAnimationSpeed"
								/>
								<output>{{ n(previewSpeed ?? state.animationSpeed) }}×</output>
							</div>
							<div class="animation-preview">
								<span>{{ t('settings.animationPreview') }}</span>
								<span ref="trial" class="trial-window" aria-hidden="true"><Terminal :size="13" /></span>
								<UiButton
									:title="t('settings.playPreview')"
									:disabled="!previewEnabled"
									@click="playPreview"
								>
									{{ t('settings.playPreview') }}
								</UiButton>
							</div>
						</div>
						<div class="settings-rows">
							<UiFormRow
								v-for="control in titlebarControls"
								:key="control.field"
								class="settings-row"
								:label="t(control.label)"
								:icon="control.icon"
								v-slot="field"
							>
								<UiSelect
									:id="field.id"
									:aria-label="t('settings.' + control.field)"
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
							<UiFormRow
								class="settings-row"
								:label="t('settings.escapeActionLabel')"
								:icon="Keyboard"
								v-slot="field"
							>
								<UiSelect
									:id="field.id"
									:model-value="state.escapeAction"
									:aria-label="t('settings.escapeAction')"
									text-align="center"
									appearance="filled"
									:options="[
										{ value: 'minimize', label: t('desktop.minimize') },
										{ value: 'close', label: t('settings.escapeClose') },
									]"
									@update:model-value="
										(escapeAction) =>
											(escapeAction === 'close' || escapeAction === 'minimize') &&
											preferences.update({ escapeAction })
									"
								/>
							</UiFormRow>
						</div>
					</div>
					<SettingsAccount
						v-else-if="section.id === 'account' && openModule === section.id"
						class="settings-account"
						:auth="auth"
						:log="log"
						:signing-out="signingOut"
						:minimized="minimized"
						@logout="emit('logout')"
					/>
				</div>
			</div>
		</div>
	</UiScrollArea>
</template>

<style scoped>
	.settings-scroll {
		block-size: 100%;
	}
	.settings-app {
		--settings-accent: light-dark(#386047, #a5cfad);
		--settings-on-accent: light-dark(white, #143427);
		--settings-soft: color-mix(in srgb, var(--settings-accent) 6%, var(--ui-surface));
		--settings-tint: color-mix(in srgb, var(--settings-accent) 10%, var(--ui-surface));
		--settings-line: color-mix(in srgb, var(--settings-accent) 12%, var(--ui-border));

		container-type: inline-size;
		inline-size: 100%;
		max-inline-size: 840px;
		padding: 16px clamp(14px, 3vw, 24px) 20px;
		margin-inline: auto;
		display: grid;
		gap: 9px;
		color: var(--ui-text);
	}
	.settings-app[data-custom-theme] {
		--settings-accent: var(--ui-primary);
		--settings-on-accent: var(--ui-primary-text);
	}
	.settings-module,
	.settings-panel,
	.settings-appearance > *,
	.surface-options > * {
		min-inline-size: 0;
	}
	.settings-module h2 {
		margin: 0;
	}
	.settings-trigger,
	.theme-option {
		display: flex;
		align-items: center;
		gap: 9px;
		border-radius: 9px;
		border: 1px solid var(--settings-line);
		background: var(--ui-surface);
		color: var(--ui-text);
		cursor: pointer;
		font: inherit;
	}
	.settings-trigger {
		inline-size: 100%;
		min-block-size: 40px;
		padding: 8px 12px;
		text-align: start;
		font-size: 14px;
		font-weight: 620;
	}
	.settings-trigger > svg:last-child {
		margin-inline-start: auto;
	}
	.settings-trigger[aria-expanded='false'] > svg,
	.theme-option[aria-pressed='false'] > svg {
		color: var(--ui-muted);
	}
	.settings-module:has(> h2 > .settings-trigger[aria-expanded='true']) {
		border-radius: 9px;
		outline: 1px solid var(--settings-line);
		outline-offset: -1px;
	}
	.settings-trigger[aria-expanded='true'] {
		border-color: transparent;
		border-radius: 9px 9px 0 0;
		background: color-mix(in srgb, var(--settings-accent) 12%, var(--ui-surface));
		color: var(--settings-accent);
	}
	.settings-trigger:focus-visible,
	.theme-option:focus-visible,
	.color-picker:focus-within {
		outline: 2px solid var(--settings-accent);
		outline-offset: 2px;
	}
	@media (hover: hover) {
		.settings-trigger[aria-expanded='true']:hover {
			background: color-mix(in srgb, var(--settings-accent) 16%, var(--ui-surface));
		}
		.settings-trigger[aria-expanded='false']:hover,
		.theme-option:hover,
		.color-picker:hover {
			border-color: var(--settings-accent);
		}
	}
	.settings-panel {
		padding: 8px 10px;
	}
	.settings-appearance {
		display: grid;
		grid-template:
			'preview source' auto
			'preview mode' auto
			'preview surfaces' auto / minmax(0, 1.2fr) minmax(310px, 1fr);
		gap: 9px 18px;
	}
	.settings-source {
		grid-area: source;
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 8px;
		color: var(--ui-muted);
		font-size: 12px;
		--ui-select-height: 30px;
		--ui-select-font-size: 12px;
		--ui-select-background: var(--settings-soft);
		--ui-select-border: transparent;
		--ui-control-padding-inline: 7px;
		--ui-control-gap: 4px;
	}
	.settings-language {
		flex: none;
		inline-size: 94px;
		--ui-control-padding-inline: 10px;
	}
	.wallpaper-picker > span {
		position: absolute;
		inset-inline-start: 8px;
		inset-block-start: 50%;
		transform: translateY(-50%);
		pointer-events: none;
		z-index: 1;
	}
	.settings-theme-picker {
		min-inline-size: 0;
		max-inline-size: 184px;
	}
	.desktop-preview {
		grid-area: preview;
		position: relative;
		display: grid;
		place-items: center;
		min-block-size: 128px;
		border-radius: 11px;
		overflow: hidden;
	}
	[data-wallpaper='silk'] {
		background: var(--ui-wallpaper-silk);
	}
	[data-wallpaper='grid'] {
		background: var(--ui-wallpaper-grid);
		background-size:
			10px 10px,
			cover,
			cover,
			cover;
	}
	[data-wallpaper='dunes'] {
		background: var(--ui-wallpaper-dunes);
		background-size: cover;
	}
	[data-wallpaper='minimal'] {
		background: var(--ui-wallpaper-minimal);
	}
	.preview-icons {
		position: absolute;
		display: flex;
		gap: 4px;
		inset: 11px auto auto 11px;
	}
	.preview-icons svg {
		background: var(--ui-surface);
		color: var(--settings-accent);
		border-radius: 4px;
		padding: 3px;
	}
	.preview-terminal,
	.trial-window {
		border: 1px solid var(--settings-line);
		border-radius: 7px;
		background: var(--ui-surface);
		box-shadow: 0 3px 0 #142b2440;
		color: var(--settings-accent);
		overflow: hidden;
	}
	.preview-terminal {
		inline-size: 61%;
		max-inline-size: 272px;
		display: grid;
		gap: 4px;
		padding: 0 9px 9px;
		font-size: 10px;
		font-weight: 650;
	}
	.preview-terminal > span {
		position: relative;
		margin: 0 -9px 2px;
		background: var(--settings-soft);
		color: var(--ui-muted);
		font-size: 9px;
		text-align: center;
		line-height: 17px;
	}
	.preview-terminal > span::before {
		content: '';
		position: absolute;
		inset: 6px auto auto 7px;
		inline-size: 4px;
		block-size: 4px;
		border-radius: 50%;
		background: #cf8269;
		box-shadow:
			6px 0 #d5b470,
			12px 0 #8da987;
	}
	.preview-terminal bdi {
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.preview-terminal div {
		display: flex;
		align-items: center;
		gap: 4px;
	}
	.preview-terminal i {
		inline-size: 42%;
		block-size: 3px;
		border-radius: 4px;
		background: color-mix(in srgb, var(--settings-accent) 34%, var(--ui-surface));
	}
	.preview-terminal div i {
		inline-size: 28%;
	}
	.preview-terminal > i:last-child {
		inline-size: 35%;
		opacity: 0.65;
	}
	.mode-field,
	.surface-options > div {
		display: grid;
		align-content: space-between;
		gap: 6px;
		color: var(--ui-muted);
		font-size: 12px;
		font-weight: 570;
	}
	.mode-field {
		grid-area: mode;
	}
	.theme-options {
		display: grid;
		grid-template-columns: repeat(3, minmax(0, 1fr));
		gap: 7px;
	}
	.theme-option {
		position: relative;
		flex-direction: column;
		justify-content: center;
		min-block-size: 50px;
		gap: 3px;
		padding: 6px 2px;
		font-size: 12px;
		font-weight: 500;
	}
	.theme-option[aria-pressed='true'] {
		border-color: var(--settings-accent);
		background: var(--settings-tint);
		color: var(--settings-accent);
		font-weight: 650;
	}
	.settings-choice-check {
		position: absolute;
		inset: 5px 5px auto auto;
		border-radius: 50%;
		padding: 2px;
		stroke-width: 3;
		background: var(--settings-accent);
		color: var(--settings-on-accent);
	}
	.surface-options {
		grid-area: surfaces;
		display: grid;
		grid-template-columns: minmax(0, 1fr) minmax(128px, 38%);
		gap: 10px;
		--ui-select-height: 42px;
		--ui-select-background: var(--settings-soft);
		--ui-select-border: transparent;
		--ui-select-font-size: 12px;
		--ui-control-padding-inline: 7px;
		--ui-control-gap: 4px;
	}
	.wallpaper-picker {
		position: relative;
		min-inline-size: 0;
	}
	.wallpaper-picker > span {
		inline-size: 34px;
		block-size: 26px;
		border-radius: 6px;
	}
	.wallpaper-picker :deep([data-ui='select']) {
		padding-inline-start: 49px;
	}
	.window-theme-color {
		position: relative;
		display: flex;
		align-items: center;
		block-size: var(--ui-select-height);
		border-radius: 9px;
		background: var(--settings-soft);
		--ui-button-height: 32px;
	}
	.window-theme-color > svg {
		position: absolute;
		inset-inline-end: 8px;
		pointer-events: none;
	}
	.color-picker {
		position: relative;
		display: flex;
		align-items: center;
		flex: 1;
		gap: 6px;
		block-size: 100%;
		padding-inline-start: 7px;
		border: 1px solid transparent;
		border-radius: inherit;
		color: var(--ui-text);
		font-variant-numeric: tabular-nums;
	}
	.color-picker span {
		inline-size: 19px;
		block-size: 19px;
		border: 1px solid color-mix(in srgb, var(--ui-text) 14%, transparent);
		border-radius: 5px;
	}
	.color-picker input {
		position: absolute;
		inset: 0;
		inline-size: 100%;
		block-size: 100%;
		opacity: 0;
		cursor: pointer;
	}
	.settings-window {
		display: grid;
		grid-template-columns: repeat(2, minmax(0, 1fr));
		gap: 16px;
	}
	.settings-rows {
		display: grid;
		gap: 5px;
		padding: 8px 12px;
		border-radius: 10px;
		background: var(--settings-soft);
		--ui-primary: var(--settings-accent);
		--ui-primary-text: var(--settings-on-accent);
		--ui-select-background: var(--settings-tint);
		--ui-select-border: transparent;
		--ui-select-center-inset: 17px;
		--ui-select-font-size: 12px;
		--ui-form-control-width: 100%;
		--ui-button-background: var(--ui-surface);
		--ui-button-border: var(--settings-line);
		--ui-button-text: var(--settings-accent);
	}
	.settings-row,
	.animation-speed,
	.animation-preview {
		display: grid;
		grid-template-columns: minmax(0, 1fr) 124px;
		align-items: center;
		gap: 9px;
		min-block-size: 40px;
		font-size: 13px;
		font-weight: 570;
	}
	.settings-row :deep([data-ui-part='form-row-label']) {
		gap: 7px;
		font-size: 13px;
		font-weight: 570;
	}
	.settings-row :deep([data-ui-part='form-row-icon']) {
		flex: none;
		color: var(--ui-muted);
	}
	.settings-row :deep([data-ui-part='form-row-control']) {
		margin-inline-start: 0;
	}
	.animation-speed,
	.animation-preview {
		grid-template-columns: max-content minmax(0, 1fr) max-content;
	}
	.animation-speed output {
		min-inline-size: 44px;
		padding: 5px;
		text-align: center;
		border-radius: 6px;
		background: var(--settings-tint);
		color: var(--settings-accent);
		font-variant-numeric: tabular-nums;
	}
	.animation-speed.is-disabled,
	.animation-speed.is-disabled output {
		color: var(--ui-muted);
	}
	.trial-window {
		justify-self: center;
		inline-size: min(66px, 100%);
		block-size: 32px;
		border-block-start: 7px solid var(--settings-tint);
		padding: 4px;
		opacity: 0;
	}
	@container (max-width: 640px) {
		.settings-appearance {
			grid-template:
				'source' auto
				'preview' clamp(116px, 36cqi, 186px)
				'mode' auto
				'surfaces' auto / minmax(0, 1fr);
		}
		.desktop-preview {
			min-block-size: 0;
		}
		.settings-window {
			grid-template-columns: minmax(0, 1fr);
			gap: 10px;
		}
	}
	@container (max-width: 300px) {
		.surface-options {
			gap: 6px;
		}
		.wallpaper-picker > span {
			inline-size: 23px;
			block-size: 23px;
		}
		.wallpaper-picker :deep([data-ui='select']) {
			padding-inline-start: 36px;
		}
		.preview-icons {
			flex-direction: column;
		}
		.settings-rows {
			--ui-select-center-inset: 15px;
			padding-inline: 8px;
		}
		.settings-row {
			grid-template-columns: minmax(0, 1fr) 114px;
		}
	}
	@container (max-width: 265px) {
		.surface-options,
		.settings-row {
			grid-template-columns: minmax(0, 1fr);
		}
	}
	@media (any-pointer: coarse) {
		.settings-trigger {
			min-block-size: 44px;
		}
		.settings-source {
			--ui-select-height: 38px;
		}
		.settings-rows {
			--ui-select-height: 40px;
			--ui-button-height: 40px;
		}
		.window-theme-color {
			--ui-button-height: 38px;
		}
	}
</style>
