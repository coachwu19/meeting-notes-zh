import { auth } from "./auth";
import { chat } from "./chat";
import { common } from "./common";
import { layout } from "./layout";
import { settings } from "./settings";
import { transcript } from "./transcript";
import { transcription } from "./transcription";

// 後面的分檔會覆蓋前面同鍵的翻譯；common 放最前面當共用預設。
export const zhTW: Record<string, string> = {
	...common,
	...auth,
	...layout,
	...chat,
	...transcript,
	...settings,
	...transcription,
};
