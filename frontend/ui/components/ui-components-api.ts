/**
 * 固定基础组件入口；按需求逐个调整组件，并在 tests/components 维护对应的 Vue 展示页。
 * 直接导出 Vue 组件及其自身类型，不建立组件注册表或动态代理。
 */
export { UiButton, UiField, UiInput, UiLoadingTiles, UiSelect, UiToastStack, UiTransition } from './ui-base-api.js';

export { default as UiDialog } from './UiDialog.vue';

export { default as UiResizeHandle } from './UiResizeHandle.vue';

export { uiResizeEdges } from '../interaction/ui-resize-api.js';

export { vSelectableAction } from '../interaction/ui-selection-api.js';

export { vToastBoundary } from '../interaction/ui-toast-boundary-api.js';

export { default as UiActionCard } from './UiActionCard.vue';

export { default as UiContextMenu } from './UiContextMenu.vue';

export { default as UiSwitch } from './UiSwitch.vue';

export { default as UiSlider } from './UiSlider.vue';

export { default as UiBadge } from './UiBadge.vue';

export { default as UiEmptyState } from './UiEmptyState.vue';

export { default as UiDropdownMenu } from './UiDropdownMenu.vue';

export { default as UiList } from './UiList.vue';

export { default as UiListItem } from './UiListItem.vue';

export { default as UiScrollArea } from './UiScrollArea.vue';

export { default as UiSection } from './UiSection.vue';

export { default as UiFormRow } from './UiFormRow.vue';

export { default as UiToolbar } from './UiToolbar.vue';

export { default as UiProgress } from './UiProgress.vue';
