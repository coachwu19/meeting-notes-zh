import { useTheme } from "@/contexts/ThemeContext";
import { APP_NAME } from "@/i18n";

// 原本是以 SVG 路徑畫出「Scriberr」字樣；TOP 版改為直接顯示系統名稱文字。
export function ScriberrTextLogo({ className = "" }: { className?: string }) {
  const { theme } = useTheme();

  // Define color based on theme
  const fillColor = theme === 'dark' ? '#ffffff' : '#000000';

  return (
    <span
      className={`${className} whitespace-nowrap text-lg font-bold leading-5 tracking-wide select-none transition-all duration-300`}
      style={{ color: fillColor }}
    >
      {APP_NAME}
    </span>
  );
}
