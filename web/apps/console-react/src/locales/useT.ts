import { useMemo } from "react";
import { useLocaleStore } from "@/stores/modules/locale";
import { t } from "@/locales";

/**
 * Hook that returns a t function bound to current locale.
 * Components using this hook will re-render when locale changes.
 */
export function useT() {
  const locale = useLocaleStore((state) => state.locale);

  return useMemo(() => {
    // t 内部每次调用都会从 locale store 读取最新语言，无需动态 require（浏览器 ESM 无 require）
    return (key: string, params?: Record<string, unknown>): string =>
      t(key, params);
  }, [locale]);
}

export default useT;
