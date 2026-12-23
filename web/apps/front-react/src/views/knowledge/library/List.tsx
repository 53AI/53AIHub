import {
  useState,
  useEffect,
  useMemo,
  useCallback,
  useRef,
  forwardRef,
  useImperativeHandle,
} from "react";
import { useNavigate } from "react-router-dom";
import { Button, Spin, message } from "antd";
import { ClockCircleOutlined, PlusOutlined } from "@ant-design/icons";
import { SvgIcon, SafeImage } from "@km/shared-components-react";
import { MoreDropdown } from "@/components/MoreDropdown";
import favoritesApi from "@/api/modules/favorites";
import { useShortcutsStore } from "@/stores/modules/shortcuts";
import { useUserStore } from "@/stores/modules/user";
import { useSpaceStore } from "@/stores/modules/space";
import { t } from "@/locales";
import { librariesApi, type LibraryItem } from "@/api/modules/libraries";
import permissionsApi from "@/api/modules/permissions";
import { PermissionEmpty } from "@/components/KMPermission";
import { checkHasKMPermission } from "@/utils/km-permission";
import {
  PERMISSION_TYPE,
  RESOURCE_TYPE,
  type PermissionType,
} from "@/components/KMPermission/constant";
import {
  ApplyDialog,
  type ApplyDialogRef,
} from "@/views/library/components/apply";
import { InfoSaveDialog, type InfoSaveDialogRef } from "./InfoSaveDialog";
import { EntityDisplay } from "@/components/EntityDisplay";
import { useAbortController } from "@/hooks/useAbortController";
import { checkVersion } from "@/utils/version";
import { VERSION_MODULE } from "@/constants/enterprise";
import { getFormatTimeStamp, cacheManager as cache, copyToClip } from "@km/shared-utils";
import { buildUrl } from "@/utils/router";
import type { SortOrder } from "../types";
import "./List.css";

interface LibraryDisplayItem extends LibraryItem {
  permission: PermissionType;
  visible: boolean;
  user_group_ids?: string[];
}

interface ListProps {
  spaceId: string;
  keyword?: string;
  sortOrder?: SortOrder;
}

export interface ListRef {
  search: (keyword: string) => void;
}

export const List = forwardRef<ListRef, ListProps>(({ spaceId, keyword = "", sortOrder = 'updated_time' }, ref) => {
  const navigate = useNavigate();
  const spaceStore = useSpaceStore();
  const shortcutsStore = useShortcutsStore();
  const userStore = useUserStore();
  useAbortController();

  const applyDialogRef = useRef<ApplyDialogRef>(null);
  const infoSaveDialogRef = useRef<InfoSaveDialogRef>(null);

  const [loading, setLoading] = useState(false);
  const [libraryList, setLibraryList] = useState<LibraryDisplayItem[]>([]);
  const [spacePermission, setSpacePermission] = useState<PermissionType>(
    PERMISSION_TYPE.viewer,
  );
  const [pinningId, setPinningId] = useState<string>("");

  const hasManagePermission = useMemo(() => {
    return checkHasKMPermission(spacePermission, PERMISSION_TYPE.manage);
  }, [spacePermission]);

  const hasViewPermission = useMemo(() => {
    return spaceStore.currentSpace?.visibility
      ? true
      : checkHasKMPermission(spacePermission, PERMISSION_TYPE.viewer);
  }, [spacePermission, spaceStore.currentSpace?.visibility]);

  // 前端排序：置顶库整体在前（置顶内按 pinned_at 倒序），普通库沿用原有排序规则
  const sortedLibraries = useMemo(() => {
    const sortKey = sortOrder as keyof LibraryItem;
    const pinnedAtOf = (item: LibraryItem) =>
      item.pinned_at ? new Date(item.pinned_at).getTime() : 0;
    return [...libraryList].sort((a, b) => {
      if (Boolean(a.is_pinned) !== Boolean(b.is_pinned)) {
        return a.is_pinned ? -1 : 1;
      }
      if (a.is_pinned) {
        return pinnedAtOf(b) - pinnedAtOf(a);
      }
      const aVal = (a[sortKey] as number) || 0;
      const bVal = (b[sortKey] as number) || 0;
      return bVal - aVal; // 降序：最新的在前
    });
  }, [libraryList, sortOrder]);

  // 根据关键词过滤列表
  const visibleLibraries = useMemo(() => {
    if (!keyword) return sortedLibraries;
    return sortedLibraries.filter((item) => item.name.includes(keyword));
  }, [sortedLibraries, keyword]);

  const loadLibraryList = useCallback(async () => {
    const list = await librariesApi.list({
      space_id: spaceId,
      with_file_count: 1,
      limit: 999,
    });

    const realItems: LibraryDisplayItem[] = list.map((item) => ({
      ...item,
      visible: true,
    }));

    setLibraryList(realItems);

    if (realItems.length > 0) {
      try {
        const permissionMap = await permissionsApi.myBatch({
          resource_type: RESOURCE_TYPE.library,
          resource_ids: realItems.map((item) => item.id),
        });
        setLibraryList((prev) =>
          prev.map((lib) => {
            const key = `${RESOURCE_TYPE.library}:${lib.id}`;
            // 如果 myBatch 没有返回权限，使用 list 返回的原始权限（继承权限）
            const batchPermission = permissionMap[key];
            const originalItem = list.find(item => item.id === lib.id);
            const originalPermission = originalItem?.permission ?? PERMISSION_TYPE.none;
            const permission = batchPermission !== undefined ? batchPermission : originalPermission;
            return { ...lib, permission };
          }),
        );
      } catch (error) {
        console.error("Failed to load library permissions:", error);
      }
    }
  }, [spaceId]);

  const loadSpacePermission = async () => {
    const res = await permissionsApi.my({
      resource_type: RESOURCE_TYPE.space,
      resource_id: spaceId,
    });
    setSpacePermission(res.max_permission);
  };

  const handleCreate = () => {
    if (!checkVersion(VERSION_MODULE.LIBRARY_COUNT)) {
      message.warning(
        t("common.feature_over_limit", { functionName: t("library.name") }),
      );
      return;
    }
    infoSaveDialogRef.current?.open();
  };

  const handleOpenLibrary = (item: LibraryDisplayItem) => {
    if (
      [PERMISSION_TYPE.loading, PERMISSION_TYPE.none].includes(
        item.permission as any,
      )
    )
      return;
    navigate(`/library/${item.id}`);
  };

  // 置顶写的是空间级全局顺序，入口只给「可管理」权限（与后端 PERMISSION_MANAGE 一致）
  const canPin = useCallback(
    (item: LibraryDisplayItem) =>
      checkHasKMPermission(
        (item.permission ?? PERMISSION_TYPE.none) as PermissionType,
        PERMISSION_TYPE.manage,
      ),
    [],
  );

  const handleTogglePin = useCallback(
    async (item: LibraryDisplayItem) => {
      if (pinningId) return;
      const nextPinned = !item.is_pinned;
      setPinningId(item.id);
      try {
        await librariesApi.pin(item.id, nextPinned);
        setLibraryList((prev) =>
          prev.map((lib) =>
            lib.id === item.id
              ? {
                  ...lib,
                  is_pinned: nextPinned,
                  pinned_at: nextPinned
                    ? new Date().toISOString()
                    : null,
                }
              : lib,
          ),
        );
        // AI 搜问「选择更多」弹窗按空间缓存知识库列表，置顶后需要失效，否则排序对不上
        await cache.delete(`libraries_list_${spaceId}`);
      } finally {
        setPinningId("");
      }
    },
    [pinningId, spaceId],
  );

  // 卡片「更多」菜单：与知识库内页（/library/:id）一致的一组操作
  const handleCardCommand = useCallback(
    async (command: string, item: LibraryDisplayItem) => {
      switch (command) {
        case "pin":
        case "unpin":
          await handleTogglePin(item);
          return;
        case "favorite":
        case "unfavorite": {
          const nextFavorite = command === "favorite";
          try {
            await favoritesApi.toggle({
              resource_type: RESOURCE_TYPE.library,
              resource_id: item.id,
            });
            setLibraryList((prev) =>
              prev.map((lib) =>
                lib.id === item.id ? { ...lib, is_favorite: nextFavorite } : lib,
              ),
            );
            message.success(
              t(nextFavorite ? "mine.favorited" : "mine.unfavorited"),
            );
          } catch (error) {
            console.error("toggle favorite failed:", error);
          }
          return;
        }
        case "share": {
          const url = buildUrl(`/library/${item.id}?eid=${userStore.info?.eid}`);
          copyToClip(url).then(() => {
            message.success(
              t("common.copied") + t("action.share") + t("common.link"),
            );
          });
          return;
        }
        case "shortcut-add": {
          try {
            await shortcutsStore.addShortcut("library", item.id);
            message.success(t("shortcut.add"));
          } catch (_error) {
            message.error("添加失败，请重试");
          }
          return;
        }
        case "shortcut-remove": {
          try {
            await shortcutsStore.removeShortcut("library", item.id);
          } catch (_error) {
            message.error(t("action.remove_failed"));
          }
          return;
        }
        case "manage":
          navigate(`/library/${item.id}/setting/info`);
          return;
        default:
          return;
      }
    },
    [handleTogglePin, navigate, shortcutsStore, userStore.info?.eid],
  );

  const cardMenuItems = useCallback(
    (item: LibraryDisplayItem) => {
      const manageable = canPin(item);
      const isShortcut = shortcutsStore.isShortcut("library", item.id);
      return [
        {
          key: item.is_pinned ? "unpin" : "pin",
          label: t(item.is_pinned ? "library.unpin" : "library.pin"),
          icon: "pushpin",
          visible: manageable,
        },
        {
          key: item.is_favorite ? "unfavorite" : "favorite",
          label: t(item.is_favorite ? "action.unfavorite" : "action.favorite"),
          icon: item.is_favorite ? "star-filled" : "star",
        },
        { key: "share", label: t("action.share"), icon: "share-two" },
        {
          key: isShortcut ? "shortcut-remove" : "shortcut-add",
          label: t(isShortcut ? "shortcut.remove" : "shortcut.add"),
          icon: isShortcut ? "delete-mode" : "add-mode",
        },
        {
          key: "manage",
          label: t("action.manage"),
          icon: "setting2",
          visible: manageable,
        },
      ];
    },
    [canPin, shortcutsStore],
  );

  const handleApplyOpen = (item: LibraryDisplayItem) => {
    applyDialogRef.current?.open({
      permission: PERMISSION_TYPE.viewer,
      resource: item,
      resourceType: RESOURCE_TYPE.library,
    });
  };

  const search = (kw: string) => {
    if (kw === keyword) return;
  };

  useImperativeHandle(ref, () => ({
    search,
  }));

  useEffect(() => {
    if (!spaceId) return;

    setLoading(true);
    loadSpacePermission()
      .then(() => {
        if (
          spaceStore.currentSpace?.visibility ||
          spacePermission >= PERMISSION_TYPE.viewer
        ) {
          return loadLibraryList();
        }
      })
      .finally(() => {
        setLoading(false);
      });

    spaceStore.setSpaceId(spaceId);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [spaceId]);

  // 卡片菜单里的「快捷访问」需要先载入当前用户的快捷方式
  useEffect(() => {
    if (userStore.is_login) {
      shortcutsStore.loadShortcuts();
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [userStore.is_login]);

  return (
    <div className="min-h-[60vh] library-list-container">
      {loading ? (
        <div className="min-h-[60vh] flex justify-center items-center">
          <Spin size="large" />
        </div>
      ) : !hasViewPermission ? (
        <div className="min-h-[60vh]">
          <PermissionEmpty>
            <Button type="primary" onClick={() => navigate("/")}>
              {t("common.back_home")}
            </Button>
          </PermissionEmpty>
        </div>
      ) : (
        <div className="mt-3 library-grid">
          {/* Library cards */}
          
          {/* Create library button */}
          {hasManagePermission && (
            <div
              className="h-[118px] rounded-lg border border-[#E8EEFA] bg-[#F7FAFF] flex justify-center items-center cursor-pointer transition-all duration-300 relative ease-linear hover:shadow-lg"
              onClick={handleCreate}
            >
              <div className="size-10 rounded-lg bg-[#E6EEFF] flex items-center justify-center mr-2">
                <PlusOutlined style={{ fontSize: "16px", color: "#2563EB" }} />
              </div>
              <div className="text-sm text-[#2563EB]">
                {t("action.create")}
                {t("module.library")}
              </div>
            </div>
          )}
          {visibleLibraries.map((item) => {
            return (
              <div
                key={item.id}
                className="group h-[118px] bg-[#fff] rounded-lg p-5 border transition-all duration-300 ease-linear flex flex-col justify-between relative cursor-pointer hover:shadow-lg"
                onClick={() => handleOpenLibrary(item)}
              >
                <div
                  className={`flex-none h-9 flex items-center justify-between ${item.permission === PERMISSION_TYPE.none ? "blur-[2px]" : ""}`}
                >
                  <div className="flex items-center gap-2 overflow-hidden flex-1">
                    <SafeImage src={item.icon} letter={item.name} className="size-[48px] object-cover text-2xl" />
                    <div className="flex-1 overflow-hidden pr-7">
                      <p className="whitespace-nowrap text-base text-primary truncate">
                        {item.name}
                      </p>
                      <p className="whitespace-nowrap text-xs text-placeholder truncate mt-1">
                        {item.description || "--"}
                      </p>
                    </div>
                  </div>
                </div>

                {/* 右上角操作区：与 logo 顶边齐平；置顶时显示实心图钉，hover 时替换成「更多」 */}
                <div className="absolute right-5 top-5">
                  {item.is_pinned && (
                    <SvgIcon
                      name="pushpin-fill"
                      size={14}
                      className={`absolute right-0 top-0 text-[#5B6069] transition-opacity duration-200 ease-out group-hover:opacity-0 ${pinningId === item.id ? "opacity-40" : ""}`}
                    />
                  )}
                  {item.permission !== PERMISSION_TYPE.none && (
                    /* 与图钉同心：20px 盒相对 14px 图钉外扩 3px，保证淡换时既不缩放也不位移 */
                    <div className="pointer-events-none absolute -right-[3px] -top-[3px] opacity-0 transition-opacity duration-200 ease-out group-hover:pointer-events-auto group-hover:opacity-100">
                      <MoreDropdown
                        icon="more-two"
                        iconSize={14}
                        size="20px"
                        placement="bottomRight"
                        backgroundColor="#F2F3F5"
                        destroyOnHidden
                        items={cardMenuItems(item)}
                        onCommand={(command) =>
                          handleCardCommand(String(command), item)
                        }
                      />
                    </div>
                  )}
                </div>

                <div
                  className={`flex items-center justify-between text-xs text-placeholder ${item.permission === PERMISSION_TYPE.none ? "blur-[2px]" : ""}`}
                >
                  <div className="flex items-center gap-2">
                    <div className="flex items-center gap-1">
                      <SvgIcon name="book-one" />
                      <span>
                        {t("library.docs_count", {
                          count: item.file_count || 0,
                        })}
                      </span>
                    </div>
                    <div className="flex items-center gap-1">
                      <SvgIcon name="people" />
                      <EntityDisplay
                        type="user"
                        id={item.creator_id}
                        mode="name"
                      />
                    </div>
                  </div>
                  <div className="flex items-center gap-1 whitespace-nowrap">
                    <ClockCircleOutlined style={{ fontSize: "14px" }} />
                    <span>
                      {getFormatTimeStamp(item.updated_time, "YYYY-MM-DD")}
                    </span>
                  </div>
                </div>

                {/* Permission overlay */}
                {item.permission === PERMISSION_TYPE.none && (
                  <div className="absolute inset-0 flex justify-center items-center">
                    <div className="absolute inset-0 bg-[#999999] opacity-20" />
                    <Button
                      type="primary"
                      ghost
                      className="relative !bg-white border-none"
                      onClick={(e) => {
                        e.stopPropagation();
                        handleApplyOpen(item);
                      }}
                    >
                      <SvgIcon name="lock" size={14} className="mr-1" />
                      {t("library.apply_permission_unlock")}
                    </Button>
                  </div>
                )}
              </div>
            );
          })}
        </div>
      )}

      <ApplyDialog ref={applyDialogRef} />
      <InfoSaveDialog
        ref={infoSaveDialogRef}
        spaceId={spaceId}
        onSuccess={loadLibraryList}
      />
    </div>
  );
});

List.displayName = "List";

export default List;
