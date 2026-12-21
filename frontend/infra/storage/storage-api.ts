type Area = 'localStorage' | 'sessionStorage';

/** 浏览器可拒绝访问。读取失败和键不存在要区分，避免覆盖另一个标签页保存的窗口位置。 */
export function readStorage(area: Area, key: string): string | null | undefined {
	try {
		return globalThis[area]?.getItem(key);
	} catch {
		return undefined;
	}
}

export function writeStorage(area: Area, key: string, value: string | null): boolean {
	try {
		if (value === null) globalThis[area].removeItem(key);
		else globalThis[area].setItem(key, value);
		return true;
	} catch {
		return false;
	}
}
