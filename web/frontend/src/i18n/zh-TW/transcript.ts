// transcript 區的介面文字。鍵為原英文字串，值為繁體中文（台灣用語）。
export const transcript: Record<string, string> = {
	// TranscriptToolbar
	"Switch to Timeline View": "切換為時間軸檢視",
	"Switch to Compact View": "切換為精簡檢視",
	"Disable Auto-Scroll": "關閉自動捲動",
	"Enable Auto-Scroll": "開啟自動捲動",
	"Toggle Notes": "顯示／隱藏筆記",
	"Rename Speakers": "重新命名講者",
	"Configure LLM in Settings": "請先到設定中設定 LLM",
	"Summarize Transcript": "產生逐字稿摘要",
	"Execution Info": "執行資訊",
	"View Logs": "檢視紀錄",
	"Download": "下載",
	"Download SRT": "下載 SRT",
	"Download Text": "下載純文字",
	"Download JSON": "下載 JSON",
	"Open Chat": "開啟對話",

	// TranscriptView
	"No transcript available.": "目前沒有逐字稿。",

	// AudioPlayer
	"Failed to load audio. Please try again.": "錄音載入失敗，請再試一次。",
	"An unexpected error occurred.": "發生未預期的錯誤。",
	"Retry": "重試",
	"Loading audio... {percent}%": "錄音載入中… {percent}%",

	// EmberPlayer
	"Playback failed.": "播放失敗。",
	"Playing": "播放中",
	"Ready": "就緒",
	"Unable to load audio stream.": "無法載入錄音串流。",
};
