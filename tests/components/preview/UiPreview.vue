<script setup lang="ts">
	import { computed, ref, watchEffect } from 'vue';
	import { Boxes, FileText, Folder, FolderOpen, Moon, RotateCcw, Search, Sun } from '@lucide/vue';
	import {
		UiActionCard,
		UiBadge,
		UiButton,
		UiContextMenu,
		UiDialog,
		UiDropdownMenu,
		UiEmptyState,
		UiField,
		UiFormRow,
		UiInput,
		UiList,
		UiListItem,
		UiLoadingTiles,
		UiProgress,
		UiScrollArea,
		UiSection,
		UiSelect,
		UiSlider,
		UiSwitch,
		UiToastStack,
		UiToolbar,
		UiTransition,
	} from '../../../frontend/ui/components/ui-components-api.js';
	import { UiTooltipLayer } from '../../../frontend/ui/components/ui-base-api.js';
	import type { UiButtonAppearance, UiToastItem } from '../../../frontend/ui/components/ui-component-types.js';

	const groups = [
		{
			title: '操作与输入',
			items: {
				UiButton: '按钮',
				UiInput: '输入框',
				UiSelect: '选择框',
				UiField: '表单字段',
				UiSwitch: '开关',
				UiSlider: '滑块',
			},
		},
		{ title: '弹层与菜单', items: { UiDialog: '对话框', UiDropdownMenu: '下拉菜单', UiContextMenu: '右键菜单' } },
		{
			title: '布局与交互',
			items: {
				UiList: '列表',
				UiListItem: '列表项',
				UiFormRow: '表单行',
				UiSection: '分区',
				UiActionCard: '操作卡片',
				UiScrollArea: '滚动区',
				UiTransition: '过渡动画',
			},
		},
		{
			title: '状态反馈',
			items: { UiBadge: '徽标', UiProgress: '进度条', UiLoadingTiles: '加载动画', UiEmptyState: '空状态' },
		},
		{
			title: '本体内部',
			items: {
				UiToolbar: '工具栏',
				UiToastStack: '通知',
				UiTooltipLayer: '悬停提示',
				UiResizeHandle: '缩放手柄',
			},
		},
	];
	const samples = groups.flatMap(({ title, items }) =>
		Object.entries(items).map(([id, label]) => ({ id, label, group: title })),
	);
	const category = ref('全部');
	const search = ref('');
	const filtered = computed(() =>
		samples.filter(
			({ id, label, group }) =>
				(category.value === '全部' || category.value === group) &&
				[id, label, group].some((text) => text.toLowerCase().includes(search.value.trim().toLowerCase())),
		),
	);
	const dark = ref(false);
	watchEffect(() => {
		document.documentElement.dataset.uiMode = dark.value ? 'dark' : 'light';
	});
	const options = [
		{ value: 'auto', label: '跟随系统' },
		{ value: 'light', label: '浅色' },
		{ value: 'dark', label: '深色' },
	];
	const actions = [
		{ id: 'copy', label: '创建副本' },
		{ id: 'rename', label: '重命名' },
		{ id: 'remove', label: '删除', separatorBefore: true, tone: 'danger' },
	] as const;
	const appearances: UiButtonAppearance[] = [
		'soft',
		'solid',
		'ghost',
		'raised',
		'chip',
		'tinted',
		'link',
		'segment',
		'subtle',
	];
	const dialog = ref(false);
	const value = ref(48);
	const visible = ref(true);
	const notices = ref<UiToastItem[]>([]);
	let nextId = 0;

	function notify(message: string) {
		notices.value = [{ id: ++nextId, message, tone: 'info' as const }, ...notices.value].slice(0, 3);
	}

	function select(id: string) {
		notify(actions.find((item) => item.id === id)!.label);
	}

	function reset() {
		search.value = '';
		category.value = '全部';
	}
</script>

<template>
	<UiTooltipLayer />
	<UiToastStack
		:items="notices"
		label="示例通知"
		close-label="关闭"
		expand-label="展开"
		collapse-label="收起"
		:position-label="(n, total) => `第 ${n} 条，共 ${total} 条`"
		@dismiss="(id) => (notices = notices.filter((item) => item.id !== id))"
	/>
	<UiDialog v-model:open="dialog" title="组件预览" close-label="关闭" resize-label="调整预览大小">
		可以拖动标题栏、调整大小，或按 Esc 关闭。
		<template #footer
			><UiButton @click="dialog = false">取消</UiButton
			><UiButton @click="dialog = false">确定</UiButton></template
		>
	</UiDialog>
	<div class="gallery">
		<header class="mast">
			<div class="brand">
				<span class="mark"><Boxes :size="23" /></span>Nexus UI
			</div>
			<UiButton
				icon-only
				appearance="ghost"
				:aria-label="dark ? '切换到浅色' : '切换到深色'"
				@click="dark = !dark"
			>
				<Sun v-if="dark" :size="20" /><Moon v-else :size="20" />
			</UiButton>
		</header>
		<main>
			<div class="intro">
				<h1>
					组件预览 <span>{{ filtered.length }}</span>
				</h1>
				<div class="search">
					<UiInput
						v-model="search"
						type="search"
						aria-label="搜索组件"
						placeholder="搜索组件名称"
						@keydown.esc="search = ''"
						><template #leading><Search :size="16" /></template
					></UiInput>
				</div>
			</div>
			<nav aria-label="组件分类">
				<UiButton
					v-for="title in ['全部', ...groups.map((group) => group.title)]"
					:key="title"
					:aria-pressed="category === title"
					:appearance="category === title ? 'solid' : 'ghost'"
					:tone="category === title ? 'primary' : 'neutral'"
					density="compact"
					@click="category = title"
					>{{ title }}</UiButton
				>
			</nav>
			<UiEmptyState v-if="!filtered.length" title="未找到组件" :icon="Search"
				><UiButton @click="reset">清除筛选</UiButton></UiEmptyState
			>
			<div class="samples">
				<article v-for="{ id, label, group } in filtered" :id="id" :key="id">
					<header class="caption">
						<h2>{{ label }}</h2>
						<code>{{ id }}</code>
						<span v-if="group === '本体内部'">内部</span>
					</header>
					<div class="stage">
						<template v-if="id === 'UiButton'">
							<UiButton @click="notify('已点击默认按钮')">默认按钮</UiButton>
							<details>
								<summary>外观变体</summary>
								<div class="variants">
									<UiButton
										v-for="style in appearances"
										:key="style"
										:appearance="style"
										@click="notify(style)"
										>{{ style }}</UiButton
									>
								</div>
							</details>
						</template>
						<UiInput v-else-if="id === 'UiInput'" aria-label="示例输入框" placeholder="请输入内容" />
						<UiSelect
							v-else-if="id === 'UiSelect'"
							aria-label="示例选择框"
							:options="options"
							placeholder="请选择"
						/>
						<UiField v-else-if="id === 'UiField'" label="显示名称" hint="用于标识此设备" v-slot="field"
							><UiInput :id="field.id" :aria-describedby="field.describedby" placeholder="我的设备"
						/></UiField>
						<UiSwitch v-else-if="id === 'UiSwitch'" aria-label="示例开关" />
						<UiSlider v-else-if="id === 'UiSlider'" v-model="value" aria-label="示例滑块" />
						<UiButton v-else-if="id === 'UiDialog'" @click="dialog = true">打开对话框</UiButton>
						<UiDropdownMenu v-else-if="id === 'UiDropdownMenu'" :items="actions" @select="select"
							><UiButton>展开菜单</UiButton></UiDropdownMenu
						>
						<UiContextMenu v-else-if="id === 'UiContextMenu'" :items="actions" @select="select"
							><UiButton>右键或长按</UiButton></UiContextMenu
						>
						<UiList v-else-if="id === 'UiList'">
							<UiListItem title="文档" :icon="Folder" /><UiListItem title="图片" :icon="Folder" />
						</UiList>
						<UiList v-else-if="id === 'UiListItem'"
							><UiListItem title="使用指南" description="Markdown 文档" :icon="FileText"
						/></UiList>
						<UiFormRow v-else-if="id === 'UiFormRow'" label="显示通知" v-slot="row"
							><UiSwitch :id="row.id"
						/></UiFormRow>
						<UiSection v-else-if="id === 'UiSection'" title="常规" description="设备与显示偏好"
							><UiFormRow label="自动亮度" v-slot="row"><UiSwitch :id="row.id" /></UiFormRow
						></UiSection>
						<UiActionCard
							v-else-if="id === 'UiActionCard'"
							label="打开文档"
							@click="notify('已点击操作卡片')"
							><span class="folder"><FolderOpen :size="22" /> 文档</span></UiActionCard
						>
						<UiScrollArea v-else-if="id === 'UiScrollArea'" class="scroller"
							><UiList><UiListItem v-for="i in 10" :key="i" :title="'项目 ' + i" /></UiList
						></UiScrollArea>
						<template v-else-if="id === 'UiTransition'">
							<UiButton @click="visible = !visible">{{ visible ? '隐藏' : '显示' }}</UiButton>
							<div class="transition">
								<UiTransition><UiBadge v-if="visible">内容</UiBadge></UiTransition>
							</div>
						</template>
						<UiBadge v-else-if="id === 'UiBadge'">默认徽标</UiBadge>
						<div class="tracks" v-else-if="id === 'UiProgress'">
							<UiProgress label="进度未知" /><UiProgress label="示例进度" :value="62" />
						</div>
						<UiLoadingTiles v-else-if="id === 'UiLoadingTiles'" label="加载动画" />
						<UiEmptyState v-else-if="id === 'UiEmptyState'" :icon="FolderOpen" title="暂无文件" />
						<UiToolbar v-else-if="id === 'UiToolbar'"
							>文档<template #actions
								><UiButton @click="notify('已点击新建')">新建</UiButton></template
							></UiToolbar
						>
						<UiButton v-else-if="id === 'UiToastStack'" @click="notify('这是一条示例通知')"
							>显示通知</UiButton
						>
						<UiButton v-else-if="id === 'UiTooltipLayer'" title="恢复默认值" @click="notify('已点击重置')"
							><template #leading><RotateCcw :size="16" /></template>悬停预览</UiButton
						>
						<UiButton v-else-if="id === 'UiResizeHandle'" @click="dialog = true"
							>在桌面弹窗中调整大小</UiButton
						>
					</div>
				</article>
			</div>
		</main>
	</div>
</template>
<style scoped>
	.gallery {
		--paper: light-dark(#fff, #24222c);
		--line: color-mix(in srgb, var(--ui-border) 70%, transparent);
		background: light-dark(#f6f6fa, #191820);
		min-height: 100dvh;
		font-size: 14px;
	}
	.mast,
	.intro,
	.brand,
	.caption,
	.variants,
	nav,
	.folder {
		display: flex;
		align-items: center;
		gap: 10px;
	}
	.mast {
		justify-content: space-between;
		padding: 14px max(5vw, calc((100vw - 1180px) / 2));
		background: var(--paper);
		border-bottom: 1px solid var(--line);
	}
	.brand {
		font: bold 19px var(--ui-font-numeral);
		letter-spacing: -0.5px;
	}
	.mark {
		display: grid;
		place-items: center;
		width: 35px;
		height: 35px;
		border-radius: 11px;
		background: var(--ui-primary);
		color: var(--ui-primary-text);
	}
	main {
		width: min(90%, 1180px);
		margin-inline: auto;
		padding: clamp(22px, 4vw, 46px) 0 70px;
	}
	.intro {
		justify-content: space-between;
		flex-wrap: wrap;
		gap: 16px;
	}
	.search {
		width: min(100%, 256px);
	}
	h1 {
		display: flex;
		align-items: center;
		gap: 12px;
		margin: 0;
		font-size: clamp(24px, 3vw, 30px);
		font-weight: 580;
	}
	h1 span {
		font: 700 15px var(--ui-font-numeral);
		color: var(--ui-primary);
		padding: 3px 10px;
		background: color-mix(in srgb, var(--ui-primary) 10%, transparent);
		border-radius: 9px;
	}
	nav {
		margin: 24px 0;
		gap: 6px;
		flex-wrap: wrap;
	}
	.samples {
		display: grid;
		grid-template-columns: repeat(auto-fill, minmax(min(100%, 322px), 1fr));
		gap: 18px;
		align-items: start;
	}
	article {
		min-width: 0;
		background: var(--paper);
		border: 1px solid var(--line);
		border-radius: 18px;
		box-shadow: 0 3px 6px #22144103;
	}
	.caption {
		padding: 18px 20px;
		border-bottom: 1px solid var(--line);
		flex-wrap: wrap;
		gap: 6px 10px;
	}
	.caption h2 {
		font-size: 15px;
		font-weight: 520;
		margin: 0;
	}
	.caption code {
		font:
			12px ui-monospace,
			monospace;
		color: var(--ui-muted);
	}
	.caption span {
		margin-inline-start: auto;
		color: var(--ui-primary);
		font-size: 11px;
	}
	.stage {
		display: flex;
		flex-direction: column;
		justify-content: center;
		align-items: center;
		padding: 22px;
		gap: 16px;
		min-height: 182px;
		background-image: radial-gradient(
			circle,
			color-mix(in srgb, var(--ui-muted) 11%, transparent) 0.8px,
			transparent 1px
		);
		background-size: 14px 14px;
		border-radius: 0 0 18px 18px;
	}
	.stage
		> :is(
			[data-ui='field'],
			[data-ui='input'],
			[data-ui='list'],
			[data-ui='form-row'],
			[data-ui='section'],
			[data-ui='toolbar'],
			.scroller,
			.tracks
		) {
		width: 100%;
		min-width: 0;
	}
	.scroller {
		height: 130px;
	}
	.tracks {
		display: grid;
		gap: 22px;
	}
	.transition {
		height: 26px;
	}
	.folder {
		justify-content: center;
	}
	details {
		width: 100%;
	}
	summary {
		color: var(--ui-muted);
		font-size: 12px;
		text-align: center;
		cursor: pointer;
	}
	.variants {
		margin-top: 16px;
		gap: 6px;
		flex-wrap: wrap;
		justify-content: center;
	}
	@media (max-width: 590px) {
		.search {
			width: 100%;
		}
		nav {
			margin: 16px 0;
			gap: 4px;
		}
		.samples {
			gap: 12px;
		}
		.stage {
			min-height: 140px;
			padding: 18px;
		}
	}
</style>
