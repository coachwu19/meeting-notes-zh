# 會議記錄系統

把會議錄音變成**繁體中文逐字稿**，自動**分辨誰在說話**，還可以用 AI **產生會議摘要**。
整套系統裝在你自己的電腦上，錄音和逐字稿都不會上傳到別人的伺服器（AI 摘要是選配，開了才會把逐字稿送到你設定的 AI 服務）。

👉 **第一次使用請看：[安裝說明.md](安裝說明.md)**（Windows／Mac 新手版）

## 功能

- 上傳錄音檔（mp3、m4a、wav…），或直接在網頁上錄音
- 繁體中文逐字稿（WhisperX），可加入專有名詞提示，提高人名、產品名的正確率
- **中文講者辨識**：分出每一句是誰講的，可以把「講者 1」改成真名；不需要任何額外帳號
- 對逐字稿提問、產生摘要（需要 OpenAI 或 Anthropic 的 API 金鑰，選配）
- 全中文介面

## 跟原版 Scriberr 的差別

本專案改寫自開源專案 [Scriberr](https://github.com/rishikanthc/Scriberr)（MIT 授權），主要修改：

- 介面繁體中文化
- 新增中文講者辨識（sherpa-onnx：pyannote segmentation-3.0 ＋ 3D-Speaker 中文聲紋模型），依講者自動切段
- 修正專有名詞提示（initial prompt）沒有生效的問題
- 多使用者：每個人只看得到自己的錄音，管理員看得到全部
- 支援 Anthropic Claude 當作摘要模型（用 OpenAI 相容設定）
- 可以跳過用不到的模型，大幅減少下載量（預設設定只需要約 7GB）
- 修正多個登入相關的錯誤

原版的英文說明保留在 [README.scriberr.md](README.scriberr.md)。

## 授權

MIT License。原始著作權屬於 Scriberr 作者，見 [LICENSE](LICENSE)。
本專案「按現狀」提供，不提供任何保證；錄音與逐字稿請自行備份。
