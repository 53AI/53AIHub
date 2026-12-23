import React, { useEffect, useMemo, useState, useCallback, useRef } from "react";
import { Typography,  Dropdown, Spin } from "antd";
import type { MenuProps } from "antd";
import { Loading3QuartersOutlined, CheckOutlined, OrderedListOutlined } from "@ant-design/icons";
import { useSearchParams } from "react-router-dom";
import { SvgIcon, Search } from "@km/shared-components-react";
import type {
  WikiCategory,
  WikiCategoryListResponse,
  WikiPageSortBy,
  WikiQueueStatusResponse,
  WikiSortOrder,
} from "@/api/modules/wiki";
import { useSpaceStore } from "@/stores/modules/space";
import { useWikiStore } from "@/stores/modules/wiki";
import { getFormatTimeStamp } from "@km/shared-utils";
import wikiApi from "@/api/modules/wiki";
import permissionsApi from "@/api/modules/permissions";
import {
  PERMISSION_TYPE,
  RESOURCE_TYPE,
  type PermissionType,
} from "@/components/KMPermission/constant";
import { useInfiniteScroll } from "@/hooks/useInfiniteScroll";
import { usePoll } from '@/hooks/usePoll';
import { useWikiPageList } from "./useWikiPageList";
import { useQueueCount } from "./useQueueCount";
import type { ActiveTab } from "./index";
import Breadcrumb from "@/components/Breadcrumb";
import { t } from "@/locales";

type SortType = "alphabetical" | "updated" | "created";

// 前端排序语义 → 后端 sort_by / sort_order
const SORT_FIELD: Record<SortType, { sortBy: WikiPageSortBy; sortOrder: WikiSortOrder }> = {
  alphabetical: { sortBy: "title", sortOrder: "asc" },
  updated: { sortBy: "updated_time", sortOrder: "desc" },
  created: { sortBy: "created_time", sortOrder: "desc" },
};

interface LeftSidebarProps {
  activeTab: ActiveTab;
  setActiveTab: (tab: ActiveTab) => void;
  selectedItemId: string;
  setSelectedItemId: (id: string) => void;
  onStatsPermissionChange?: (spaceId: string, canViewStats: boolean) => void;
}

const SORT_I18N_KEY: Record<SortType, string> = {
  alphabetical: "wiki.sort.alphabetical",
  updated: "wiki.sort.updated",
  created: "wiki.sort.created",
};

const buildSortMenuItems = (current: SortType): MenuProps["items"] =>
  (Object.keys(SORT_I18N_KEY) as SortType[])
    // 暂时隐藏「字母顺序」选项（保留其逻辑，仅不在下拉中展示）
    .filter((key) => key !== "alphabetical")
    .map((key) => ({
    key,
    label: (
      <div
        className={`min-w-[120px] flex items-center justify-between gap-3 ${
          key === current ? "text-theme" : "text-primary"
        }`}
      >
        <span className="text-sm">{t(SORT_I18N_KEY[key])}</span>
        {key === current && <CheckOutlined className="text-xs" />}
      </div>
    ),
  }));

// 暂时隐藏右侧排序索引条（A-Z 快速定位 + 排序标签），置为 true 可恢复
const SHOW_SORT_INDEX = false;

const LeftSidebar: React.FC<LeftSidebarProps> = ({
  activeTab,
  setActiveTab,
  selectedItemId,
  setSelectedItemId,
  onStatsPermissionChange,
}) => {
  const [searchText, setSearchText] = useState("");
  const [debouncedKeyword, setDebouncedKeyword] = useState("");
  const [sortType, setSortType] = useState<SortType>("updated");
  // 当前选中分类 ID（URL 序列化，支持外部链接直跳到指定分类列表；null=未筛选，0 也是合法分类 id）
  const [searchParams, setSearchParams] = useSearchParams();
  const [activeCategoryId, setActiveCategoryId] = useState<string | null>(() => {
    return searchParams.get("category_id")
  });

  const spaceId = useSpaceStore((state) => state.spaceId);
  const currentSpace = useSpaceStore((state) => state.currentSpace);
  // 共享 pagesData 仍供 RightContent（按 slug 查 pageId）/ 选择器弹窗使用
  const loadPages = useWikiStore((state) => state.loadPages);

  // 分类列表（侧栏标签）
  const [categories, setCategories] = useState<WikiCategory[]>([]);
  const [statsPermission, setStatsPermission] = useState({ spaceId: "", canViewStats: false });
  const canViewStats = statsPermission.spaceId === spaceId && statsPermission.canViewStats;

  // 空间页面生成/向量化队列状态
  const [queueStatusData, setQueueStatusData] = useState<WikiQueueStatusResponse | null>(null);
  const progressRequestId = useRef(0);

  // 记录上一次的待处理数量
  const prevPendingCountRef = useRef(0);

  // 标记是否已执行过首次滚动定位
  const hasScrolledToSelectedRef = useRef(false);

  // 当前已加载页面的权限缓存：pageId -> 当前用户权限等级
  // 默认视为「有访问权限」，待 myBatch 返回后再决定是否模糊展示摘要
  const [permissionMap, setPermissionMap] = useState<Record<string, PermissionType>>({});

  // 用 ref 拿到最新的 permissionMap，避免在 useEffect 依赖里带上它导致循环
  const permissionMapRef = useRef<Record<string, PermissionType>>({});
  permissionMapRef.current = permissionMap;

  // 防竞态：仅采纳最新一次请求的响应
  const permissionReqIdRef = useRef(0);
  const sidebarScrollRef = useRef<HTMLDivElement | null>(null);

  // 搜索关键词防抖由 Search 组件的 onDebouncedChange 提供

  // 服务端驱动的分页列表：标签 / 关键词 / 排序变化自动重置重查
  const {
    items,
    loading,
    hasMore,
    loadMore,
    reload: reloadPages,
  } = useWikiPageList({
    spaceId,
    categoryId: activeCategoryId ?? undefined,
    keyword: debouncedKeyword,
    sortBy: SORT_FIELD[sortType].sortBy,
    sortOrder: SORT_FIELD[sortType].sortOrder,
  });

  const { sentinelRef } = useInfiniteScroll({
    hasMore,
    loadingMore: loading,
    onLoadMore: loadMore,
    threshold: 120,
    rootRef: sidebarScrollRef,
  });

  // 加载分类列表（侧栏标签）
  const loadCategories = useCallback(async () => {
    if (!spaceId) return;
    setStatsPermission({ spaceId, canViewStats: false });
    onStatsPermissionChange?.(spaceId, false);
    try {
      const res: WikiCategoryListResponse = await wikiApi.categories(spaceId);
      const canView = res.can_view_stats === true;
      setCategories(res.items ?? []);
      setStatsPermission({ spaceId, canViewStats: canView });
      onStatsPermissionChange?.(spaceId, canView);
    } catch (err) {
      setStatsPermission({ spaceId, canViewStats: false });
      onStatsPermissionChange?.(spaceId, false);
      console.error("[LeftSidebar] categories error:", err);
    }
  }, [spaceId, onStatsPermissionChange]);

  useEffect(() => {
    loadCategories();
  }, [loadCategories]);

  // URL ?category_id= 变化（前进/后退/直链）时同步选中分类
  useEffect(() => {
    const category_id = searchParams.get("category_id");
    setActiveCategoryId((prev) => (category_id === prev ? prev : category_id));
  }, [searchParams]);

  // 分类即必选：URL 未带分类、或带的分类不属于当前空间（切换空间后残留）时，
  // 默认选中第一个分类并写回 URL；已有有效分类则不改写，避免覆盖用户选择
  useEffect(() => {
    if (categories.length === 0) return;
    const urlCategoryId = searchParams.get("category_id");
    if (urlCategoryId && categories.some((cat) => String(cat.id) === urlCategoryId)) return;
    const firstCategoryId = String(categories[0].id);
    setSearchParams(
      (prev) => {
        prev.set("category_id", firstCategoryId);
        return prev;
      },
      { replace: true },
    );
  }, [categories, searchParams, setSearchParams]);

  // 计算待处理任务数量（生成 + 向量化两个队列的 total = queued + running），用于显示和轮询
  const pendingCount = useMemo(() => {
    if (!queueStatusData) return 0;
    return ["generation", "vectorization"].reduce((sum, key) => {
      return sum + (queueStatusData[key as keyof WikiQueueStatusResponse].total ?? 0);
    }, 0);
  }, [queueStatusData]);


  // 加载队列状态的函数
  const loadProgress = useCallback(async () => {
    if (!spaceId || !canViewStats) return;
    const currentRequest = ++progressRequestId.current;
    try {
      const res = await wikiApi.queueStatus({ space_id: spaceId });
      if (currentRequest !== progressRequestId.current) return;
      setQueueStatusData(res);
    } catch (err) {
      console.error('[LeftSidebar] queue status error:', err);
    }
  }, [spaceId, canViewStats]);

  const { counts: queueCounts } = useQueueCount(spaceId, undefined, canViewStats);
  const failedQueueCount = queueCounts.failed ?? 0;
  const activeDocumentCount = (queueCounts.pending ?? 0) + (queueCounts.processing ?? 0) + (queueCounts.waiting ?? 0);

  // 使用轮询，每10秒请求一次
  const { start: startPolling, stop: stopPolling } = usePoll(loadProgress, 10000);

  // 初始加载一次
  useEffect(() => {
    setQueueStatusData(null);
    prevPendingCountRef.current = 0;
    if (canViewStats) loadProgress();
    return () => { ++progressRequestId.current; };
  }, [loadProgress, canViewStats]);

  // 根据是否有待处理任务启动/停止轮询
  useEffect(() => {
    if (canViewStats && (pendingCount > 0 || failedQueueCount > 0 || activeDocumentCount > 0)) {
      startPolling();
    } else {
      stopPolling();
    }
  }, [canViewStats, pendingCount, failedQueueCount, activeDocumentCount, startPolling, stopPolling]);

  // 当待处理数量从 > 0 变为 0 时，刷新列表与分类
  useEffect(() => {
    if (prevPendingCountRef.current > 0 && pendingCount === 0 && spaceId) {
      // 刷新共享缓存（供 RightContent / 选择器弹窗），并重查侧栏列表与分类
      useWikiStore.setState({ pagesSpaceId: "", pagesData: [] });
      loadPages(spaceId);
      reloadPages();
      loadCategories();
    }
    prevPendingCountRef.current = pendingCount;
  }, [pendingCount, spaceId, loadPages, reloadPages, loadCategories]);

  // 按需批量拉取当前可见页面的权限：无权限时摘要需模糊展示
  // 设计：
  //   1) 用 ref 持有最新的 permissionMap，使本 effect 仅以 [items] 作依赖，避免无意义循环
  //   2) reqIdRef 防止快速滚动期间旧响应当作新数据写入
  //   3) 列表清空（切空间 / 切标签）时清空缓存，防止跨空间污染
  useEffect(() => {
    if (items.length === 0) {
      setPermissionMap({});
      return;
    }

    const known = permissionMapRef.current;
    const missing = items.filter((item) => !(item.id in known));
    if (missing.length === 0) return;

    const missingIds = missing.map((item) => item.id);
    const reqId = ++permissionReqIdRef.current;

    permissionsApi
      .myBatch({
        resource_type: RESOURCE_TYPE.wiki_page,
        resource_ids: missingIds,
      })
      .then((batchMap) => {
        if (reqId !== permissionReqIdRef.current) return;
        setPermissionMap((prev) => {
          const next = { ...prev };
          for (const id of missingIds) {
            const key = `${RESOURCE_TYPE.wiki_page}:${id}`;
            // myBatch 未返回视为无权限（与 library/List 行为一致）
            next[id] = batchMap[key] ?? PERMISSION_TYPE.none;
          }
          return next;
        });
      })
      .catch((err) => {
        console.error('[LeftSidebar] wiki page permissions error:', err);
        if (reqId !== permissionReqIdRef.current) return;
        setPermissionMap((prev) => {
          const next = { ...prev };
          for (const id of missingIds) {
            next[id] = PERMISSION_TYPE.none;
          }
          return next;
        });
      });
  }, [items]);

  // 页面列表加载完成后，首次滚动到 selected 对应的项目
  useEffect(() => {
    // 只执行一次
    if (hasScrolledToSelectedRef.current) return;
    if (!selectedItemId || items.length === 0) return;

    // 检查 selectedItemId 是否在列表中
    const exists = items.some((item) => item.slug === selectedItemId);
    if (!exists) return;

    // 标记已执行
    hasScrolledToSelectedRef.current = true;

    // 延迟执行确保 DOM 已渲染
    const timer = setTimeout(() => {
      const element = document.getElementById(`wiki-item-${selectedItemId}`);
      if (element) {
        element.scrollIntoView({ behavior: "smooth", block: "center" });
      }
    }, 100);

    return () => clearTimeout(timer);
  }, [selectedItemId, items]);

  // 进入 list 模式但 URL 未指定选中项时，自动选中列表第一项
  // 适用于从知识面板点击「摘要 / 实体 / 概念」卡片进入 wiki 的场景
  useEffect(() => {
    if (activeTab !== "list") return;
    if (selectedItemId) return;
    if (items.length === 0 || loading) return;

    const first = items[0];
    setSelectedItemId(first.slug);
    setSearchParams(
      (prev) => {
        prev.set("selected", first.slug);
        prev.delete("sub");
        prev.delete("vd-type");
        return prev;
      },
      { replace: true },
    );
  }, [activeTab, selectedItemId, items, loading, setSelectedItemId, setSearchParams]);

  // 分类标签展示
  const tags = useMemo(() => {
    return categories.map((cat) => ({
      id: String(cat.id),
      name: cat.name,
      count: canViewStats ? cat.page_count : undefined,
    }));
  }, [categories, canViewStats]);

  // 搜索态：有关键词时隐藏标签（改为全局搜索）
  const isSearching = searchText.trim().length > 0;

  return (
    <div className="w-[280px] pt-5 h-full flex flex-col border-r border-gray-200 bg-white shrink-0 min-h-0">
      <div className="px-3 flex items-center gap-1 text-sm text-secondary">
        <Breadcrumb
          className="text-sm"
          items={[
            {
              path: `/knowledge`,
              i18nKey: "module.knowledge",
            },
            {
              path: spaceId ? `/knowledge?space_id=${spaceId}` : "/knowledge",
              label: currentSpace?.name ?? t("module.space"),
              linkable: true,
            },
          ]}
        />
      </div>
      <div className="px-3 flex items-center gap-2.5 mt-3">
        <div className="size-[26px] rounded bg-[#E6EEFF] flex items-center justify-center text-theme">
          <SvgIcon name="database-k" />
        </div>
        <div className="text-lg text-primary">{t('module.dynamic_knowledge')}</div>
      </div>

      {/* 页面搜索只用于页面列表 */}
      <div className="px-3 flex items-center gap-2 mt-4">
        <Search
          mode="expanded"
          value={searchText}
          onInput={(val) => setSearchText(val)}
          onDebouncedChange={(val) => setDebouncedKeyword(val)}
          placeholder={t("dynamic_knowledge.search_placeholder")}
          className="flex-1 min-w-0"
        />
        {!isSearching && (
          <Dropdown
            menu={{
              items: buildSortMenuItems(sortType),
              onClick: ({ key }) => setSortType(key as SortType),
            }}
            trigger={["click"]}
            placement="bottomRight"
          >
            <div
              className="shrink-0 size-8 flex items-center justify-center rounded-md border  text-[#6B7280] hover:text-blue-500 hover:border-blue-500 hover:bg-gray-50 cursor-pointer"
              title={t(SORT_I18N_KEY[sortType])}
            >
              <SvgIcon name="sort-one" />
            </div>
          </Dropdown>
        )}
      </div>
      {/* 顶部待处理任务提示 */}
      {(canViewStats && activeTab !== "queue" && pendingCount > 0) && (
        <div className="h-8 bg-[#F3F3F3] text-primary px-3 mx-3 rounded-md text-sm flex items-center gap-2 mt-3">
          {pendingCount > 0 && (
            <>
              <Loading3QuartersOutlined spin style={{ color: "#2563EB" }} />
              <span className="truncate">{t("dynamic_knowledge.queue_pending_tip", { count: pendingCount })}</span>
            </>
          )}
        </div>
      )}
      {/* Tabs (Vertical Menu) */}
      <div className="px-3 mt-3 space-y-2">
        <div
          className={`h-9 flex items-center gap-2 px-3 rounded-md cursor-pointer transition-colors ${activeTab === "index" ? "bg-blue-50 text-theme font-medium" : "text-primary hover:bg-gray-100"}`}
          onClick={() => {
            setSearchParams(
              (prev) => {
                prev.set("sub", "index");
                prev.delete("selected");
                return prev;
              },
              { replace: true },
            );
          }}
        >
          <SvgIcon name="bill" size={17} />
          <span className="text-sm">{t("wiki.page_type.index")}</span>
        </div>
        <div
          className={`h-9 flex items-center gap-2 px-3 rounded-md cursor-pointer transition-colors ${activeTab === "queue" ? "bg-blue-50 text-theme font-medium" : "text-primary hover:bg-gray-100"}`}
          onClick={() => {
            setSearchParams(
              (prev) => {
                prev.set("sub", "queue");
                prev.delete("selected");
                return prev;
              },
              { replace: true },
            );
          }}
        >
          <OrderedListOutlined />
          <span className="text-sm flex-1">{t("wiki.queue.title")}</span>
          {canViewStats && failedQueueCount > 0 && (
            <span className="min-w-5 h-5 px-1 rounded-full bg-[#FFF1F0] text-[#F04438] text-xs flex items-center justify-center">
              {failedQueueCount > 99 ? "99+" : failedQueueCount}
            </span>
          )}
        </div>
        <div
          className={`h-9 flex items-center gap-2 px-3 rounded-md cursor-pointer transition-colors ${activeTab === "logs" ? "bg-blue-50 text-theme font-medium" : "text-primary hover:bg-gray-100"}`}
          onClick={() => {
            setSearchParams(
              (prev) => {
                prev.set("sub", "logs");
                prev.delete("selected");
                return prev;
              },
              { replace: true },
            );
          }}
        >
          <SvgIcon name="notes" />
          <span className="text-sm">{t("logs.title")}</span>
        </div>
      </div>

      <div className="border-t m-3"></div>
      {/* 分类标签列表（搜索时隐藏） */}
      {!isSearching && (
        <div className="px-3 flex flex-wrap gap-1.5">
          {tags.map((tag) => {
            const isActive = activeCategoryId === tag.id;
            return (
              <div
                key={tag.id}
                onClick={() => {
                  setSearchText("");
                  setDebouncedKeyword("");
                  setActiveCategoryId(tag.id);
                  setSearchParams(
                    (prev) => {
                      prev.set("category_id", String(tag.id));
                      return prev;
                    },
                    { replace: true },
                  );
                }}
                className={`h-6 px-2 text-xs rounded-xl cursor-pointer flex items-center gap-1 ${
                  isActive
                    ? "bg-blue-50 text-theme"
                    : "bg-[#F7F8FA] text-[#6B7280] hover:text-blue-500"
                }`}
              >
                <span>{tag.name}</span>
                {tag.count != null && <span>{tag.count}</span>}
              </div>
            );
          })}
        </div>
      )}

      {/* 列表容器 (含A-Z) */}
      <div className="flex-1 overflow-hidden relative flex flex-col mt-3 min-h-0 bg-white">
        <div ref={sidebarScrollRef} className="flex-1 px-3 space-y-1 overflow-y-auto">
          {loading && items.length === 0 ? (
            <div className="h-full flex items-center justify-center py-10">
              <Spin />
            </div>
          ) : items.length === 0 ? (
            <div className="text-center text-xs text-[#9CA3AF] py-6">
              {t("wiki.empty_knowledge")}
            </div>
          ) : (
            <>
              {items.map((item) => (
                <div
                  key={item.id}
                  id={`wiki-item-${item.slug}`}
                  onClick={() => {
                    setActiveTab("list");
                    setSelectedItemId(item.slug);
                    setSearchParams(
                      (prev) => {
                        prev.set("selected", item.slug);
                        prev.delete("sub");
                        prev.delete("vd-type");
                        return prev;
                      },
                      { replace: true },
                    );
                  }}
                  className={`px-3 py-2.5 cursor-pointer transition-colors rounded-lg ${selectedItemId === item.slug && activeTab === "list" ? "bg-[#F2F6FF]" : "hover:bg-gray-50"}`}
                >
                  <Typography.Text ellipsis={{ tooltip: item.title }} className="!block text-sm text-main">{item.title}</Typography.Text>
                  <p
                    className={`text-xs text-[#6B7280] line-clamp-2 my-1.5 ${
                      permissionMap[item.id] === PERMISSION_TYPE.none ? "blur-[2px]" : ""
                    }`}
                  >
                    {item.summary}
                  </p>
                  <div className="text-[11px] text-[#9CA3AF]">
                    {t("wiki.last_updated_label")} {getFormatTimeStamp(item.updated_time)}
                  </div>
                </div>
              ))}

              {/* 滚动加载哨兵 + 加载指示 */}
              <div ref={sentinelRef} className="h-px" />
              {hasMore && loading && (
                <div className="flex justify-center py-3">
                  <Spin size="small" />
                </div>
              )}
            </>
          )}
        </div>

        {/* 暂时隐藏字母排序及右侧纵向排序标签（SHOW_SORT_INDEX 仍保留以便日后恢复） */}
        {!isSearching && SHOW_SORT_INDEX && sortType === "alphabetical" && (
          <div className="absolute right-1 top-4 bottom-4 w-4 flex flex-col items-center text-[10px] text-gray-400 font-medium z-10">
            {"ABCDEFGHIJKLMNOPQRSTUVWXYZ".split("").map((char) => (
              <div
                key={char}
                className="hover:text-blue-500 cursor-pointer w-full text-center hover:bg-gray-100 rounded-sm leading-none"
                onClick={() => {
                  const target = items.find((item) =>
                    item.title.toUpperCase().startsWith(char),
                  );
                  if (target) {
                    const element = document.getElementById(
                      `wiki-item-${target.slug}`,
                    );
                    if (element) {
                      element.scrollIntoView({
                        behavior: "smooth",
                        block: "start",
                      });
                    }
                  }
                }}
              >
                {char}
              </div>
            ))}
          </div>
        )}
      </div>
    </div>
  );
};

export default LeftSidebar;
