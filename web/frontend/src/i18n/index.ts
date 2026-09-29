// TOP 會議記錄系統：介面文字翻譯。
//
// 用法：t("Upload Audio")、t("{count} files selected", { count: 3 })
// 鍵值就是原本的英文字串；對照表缺字時會直接顯示英文，不會壞畫面。
// 對照表依功能分檔放在 ./zh-TW/，合併原作者新版時只要補新字串。
import { zhTW } from "./zh-TW";

export type TranslationVars = Record<string, string | number>;

export function t(key: string, vars?: TranslationVars): string {
	const template = zhTW[key] ?? key;
	if (!vars) return template;
	return template.replace(/\{(\w+)\}/g, (match, name: string) =>
		name in vars ? String(vars[name]) : match,
	);
}

export const APP_NAME = "會議記錄系統";
