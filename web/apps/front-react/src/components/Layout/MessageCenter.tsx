import { useState, useEffect, useRef, useMemo, useCallback } from "react";
import { useNavigate } from "react-router-dom";
import {
  Popover,
  Checkbox,
  Button,
  Avatar,
  message,
  Dropdown,
  Image,
  Tooltip,
  Typography,
} from "antd";
import {
  CloseOutlined,
  MessageOutlined,
  LoadingOutlined,
  DownOutlined,
  CheckOutlined,
} from "@ant-design/icons";
import { useUserStore } from "@/stores/modules/user";
import { useNotificationStore } from "@/stores/modules/notification";
import notificationsApi from "@/api/modules/notifications";
import approvalsApi from "@/api/modules/approvals";
import { getPublicPath } from "@/utils/config";
import { RolePopover } from "@/components/KMPermission";
import {
  PERMISSION_TYPE,
  RESOURCE_TYPE,
} from "@/components/KMPermission/constant";
import type { PermissionType } from "@/components/KMPermission/constant";
import type { NotificationListParams, RawNotificationItem } from "@/api/modules/notifications/types";
import { getFormatTimeStamp } from "@km/shared-utils";
import "./MessageCenter.css";

import { SvgIcon } from "@km/shared-components-react";
import { useResponsive } from "@/hooks/useResponsive";

const APPROVE_STATUS = {
  pending: 0,
  approved: 1,
  rejected: 2,
} as const;

const MESSAGE_TYPE = {
  system: "system",
  pending: "pending",
  mention_comment: "mention_comment",
} as const;


interface MessageCenterProps {
  externalOpen?: boolean;
  onExternalClose?: () => void;
  anchor?: React.ReactNode;
  children?: React.ReactNode;
}

export function MessageCenter({ externalOpen, onExternalClose, anchor, children }: MessageCenterProps = {}) {
  const navigate = useNavigate();
  const userStore = useUserStore();
  const { isMobile } = useResponsive();
  const scrollRef = useRef<HTMLDivElement>(null);
  const offsetRef = useRef(0);
  const readingNotificationIdsRef = useRef(new Set<number>());

  const [isOpen, setIsOpen] = useState(false);
  const [onlyUnread, setOnlyUnread] = useState(false);
  const [activeTab, setActiveTab] = useState("all");
  const [messages, setMessages] = useState<RawNotificationItem[]>([]);
  const [loading, setLoading] = useState(false);
  const [markAllReadLoading, setMarkAllReadLoading] = useState(false);
  const [hasMore, setHasMore] = useState(true);
  const [, setOffset] = useState(0);
  const unreadCount = useNotificationStore((s) => s.unreadTotal);
  const pendingActionTotal = useNotificationStore((s) => s.pendingActionTotal);
  const messageStats = useNotificationStore((s) => s.counts);
  const decreaseUnread = useNotificationStore((s) => s.decreaseUnread);
  const decreasePendingAction = useNotificationStore((s) => s.decreasePendingAction);
  const clearUnread = useNotificationStore((s) => s.clearUnread);
  const refreshStats = useNotificationStore((s) => s.refresh);
  const refreshStatsDeferred = useNotificationStore((s) => s.refreshDeferred);
  const limit = 20;

  const tabs = useMemo(
    () => [
      { key: "all", label: "全部", count: unreadCount },
      // 待处理是审批任务数，不是未读通知数；查看后仍应保留，处理后才减少。
      { key: "pending", label: "待处理", count: pendingActionTotal },
      {
        key: "mention_comment",
        label: "@与评论",
        count: messageStats.mention_comment,
      },
      { key: "system", label: "系统消息", count: messageStats.system },
    ],
    [unreadCount, pendingActionTotal, messageStats],
  );
  const filteredMessages = useMemo(() => {
    let filtered = messages;

    // 按标签页过滤
    if (activeTab !== "all") {
      filtered = filtered.filter((m) => m.type === activeTab);
    }

    // 待处理列表只看审批状态；通知已读不代表申请已处理。
    if (activeTab === MESSAGE_TYPE.pending) {
      filtered = filtered.filter((m) => m.approval?.status === APPROVE_STATUS.pending);
    }

    // 按未读状态过滤
    // 待处理是独立的申请队列，不受“只看未读”筛选影响。
    if (onlyUnread && activeTab !== MESSAGE_TYPE.pending) {
      filtered = filtered.filter((m) => !m.is_read);
    }

    return filtered;
  }, [messages, activeTab, onlyUnread]);

  // 格式化时间
  const formatTime = (timestamp: number) => {
    try {
      const date = new Date(timestamp);
      return getFormatTimeStamp(date.toISOString());
    } catch {
      return new Date(timestamp).toLocaleString();
    }
  };

  // 获取资源类型名称
  const getResourceTypeName = (resourceType: number) => {
    switch (resourceType) {
      case RESOURCE_TYPE.space:
        return "申请团队空间权限";
      case RESOURCE_TYPE.library:
        return "申请知识库权限";
      case RESOURCE_TYPE.file:
        return "申请文件权限";
      default:
        return "申请权限";
    }
  };

  // 处理资源点击
  const handleResourceClick = (notification: RawNotificationItem) => {
    const resource = notification.content_parsed?.resource;
    const resourceType = notification.content_parsed?.resource_type;

    if (!resource) return;

    if (resourceType === RESOURCE_TYPE.space) {
      navigate(`/knowledge?space_id=${resource.id}`);
    } else if (resourceType === RESOURCE_TYPE.library) {
      navigate(`/library/${resource.id}`);
    } else if (resourceType === RESOURCE_TYPE.file) {
      navigate(`/library/${resource.library_id}/file/${resource.id}`);
    }
  };

  // 已读写操作后等 1s 再校正，避开服务端统计的写入延迟
  const fetchMessageStatsDeferred = () => refreshStatsDeferred();

  // 获取消息列表
  const fetchMessages = useCallback(
    async (
      reset = false,
      tabOverride?: string,
      onlyUnreadOverride?: boolean,
    ) => {
      if (loading) return;

      setLoading(true);

      try {
        const currentTab = tabOverride ?? activeTab;
        const currentOnlyUnread = onlyUnreadOverride ?? onlyUnread;
        const currentOffset = reset ? 0 : offsetRef.current;

        const params: NotificationListParams = {
          type: currentTab === "all" ? undefined : (currentTab as NotificationListParams["type"]),
          // 待处理按审批状态筛选，不随 is_read 变化；其他消息可按未读筛选。
          handled: currentTab === MESSAGE_TYPE.pending ? "pending" as const : undefined,
          is_read: currentOnlyUnread && currentTab !== MESSAGE_TYPE.pending ? "unread" as const : undefined,
          offset: currentOffset,
          limit,
        };
        const response = await notificationsApi.list(params);
        const newMessages = response.list || [];

        if (reset) {
          setMessages(newMessages);
          const newOffset = response.offset + newMessages.length;
          setOffset(newOffset);
          offsetRef.current = newOffset;
        } else {
          setMessages((prev) => [...prev, ...newMessages]);
          const newOffset = response.offset + newMessages.length;
          setOffset(newOffset);
          offsetRef.current = newOffset;
        }

        setHasMore(newMessages.length === limit);
      } catch (error) {
        console.error("获取消息列表失败:", error);
      } finally {
        setLoading(false);
      }
    },
    [activeTab, onlyUnread, loading, limit],
  );

  // 标记消息为已读：只影响查看提醒，不改变申请的业务处理状态
  const markAsRead = async (notification: RawNotificationItem) => {
    const notificationId = notification.id;
    if (notification.is_read || readingNotificationIdsRef.current.has(notificationId)) return;

    readingNotificationIdsRef.current.add(notificationId);
    try {
      await notificationsApi.read(notificationId);
      notification.is_read = true;
      setMessages((prev) =>
        prev.map((item) =>
          item.id === notificationId ? { ...item, is_read: true } : item,
        ),
      );
      decreaseUnread(notification.type);
      fetchMessageStatsDeferred();
    } catch (error) {
      console.error("标记消息已读失败:", error);
    } finally {
      readingNotificationIdsRef.current.delete(notificationId);
    }
  };
  // 更新消息状态：仅更新审批状态，不修改消息已读状态
  const updateMessageStatus = (
    notificationId: number,
    status: number,
    approverInfo: any,
  ) => {
    setMessages((prev) =>
      prev.map((m) =>
        m.id === notificationId
          ? {
              ...m,
              approval: {
                ...m.approval,
                status,
                approver_info: approverInfo,
              },
            }
          : m,
      ),
    );
  };

  // 处理同意
  const handleApprove = async (notification: RawNotificationItem) => {
    try {
      const approvalId = notification.approval_id;
      const permission = notification.content_parsed?.permission;

      await approvalsApi.approve(approvalId, {
        permission: (permission ?? PERMISSION_TYPE.viewer) as PermissionType,
      });
      await markAsRead(notification);

      // 更新消息状态
      updateMessageStatus(notification.id, APPROVE_STATUS.approved, {
        user_id: userStore.info.user_id,
        nickname: userStore.info.nickname,
        avatar: userStore.info.avatar,
      });
      decreasePendingAction();
      fetchMessageStatsDeferred();

      message.success("申请已通过");
    } catch (error) {
      console.error("同意申请失败:", error);
    }
  };

  // 处理拒绝
  const handleReject = async (notification: RawNotificationItem) => {
    try {
      const approvalId = notification.approval_id;

      await approvalsApi.reject(approvalId);
      await markAsRead(notification);

      // 更新消息状态
      updateMessageStatus(notification.id, APPROVE_STATUS.rejected, {
        user_id: userStore.info.user_id,
        nickname: userStore.info.nickname,
        avatar: userStore.info.avatar,
      });
      decreasePendingAction();
      fetchMessageStatsDeferred();

      message.success("申请已拒绝");
    } catch (error) {
      console.error("拒绝申请失败:", error);
    }
  };

  // 处理标签页切换
  const handleTabChange = (tabKey: string) => {
    setActiveTab(tabKey);
    setOffset(0);
    offsetRef.current = 0;
    setHasMore(true);
    fetchMessages(true, tabKey);
  };

  // 处理滚动事件
  const handleScroll = useCallback(
    (e: React.UIEvent<HTMLDivElement>) => {
      const { scrollTop, scrollHeight, clientHeight } = e.currentTarget;

      // 当滚动到底部附近时加载更多
      if (
        scrollHeight - scrollTop - clientHeight < 100 &&
        hasMore &&
        !loading
      ) {
        fetchMessages();
      }
    },
    [hasMore, loading],
  );

  // 处理清空已读
  const handleMarkAllRead = async () => {
    if (markAllReadLoading) return;
    setMarkAllReadLoading(true);
    try {
      await notificationsApi.read_all();
      setMessages((prev) => prev.map((m) => ({ ...m, is_read: true })));
      clearUnread();
      fetchMessageStatsDeferred();
      message.success("所有消息已标记为已读");
    } catch (error) {
      console.error("标记所有消息已读失败:", error);
    } finally {
      setMarkAllReadLoading(false);
    }
  };

  // 查看消息时清除未读提醒；申请处理状态由审批结果单独决定
  const handleMessageHover = (notification: RawNotificationItem) => {
    if (!notification.is_read) {
      void markAsRead(notification);
    }
  };
  // 处理关闭
  const handleClose = () => {
    if (externalOpen !== undefined) {
      onExternalClose?.();
    } else {
      setIsOpen(false);
    }
  };

  // 渲染待处理消息内容
  const renderPendingMessage = (notification: RawNotificationItem) => (
    <>
      <div className="flex-1 min-w-0">
        <div className="flex items-center gap-1 mb-1">
          <Typography.Text
            ellipsis={{ tooltip: notification.sender?.nickname || "系统" }}
            className="!text-sm !font-medium text-[#1D1E1F]"
          >
            {notification.sender?.nickname || "系统"}
          </Typography.Text>
          <span className="text-sm text-[#1D1E1F] whitespace-nowrap">
            {getResourceTypeName(
              notification.content_parsed?.resource_type ?? 0,
            )}
          </span>
          <RolePopover
            value={
              (notification.content_parsed?.permission ??
                PERMISSION_TYPE.viewer) as PermissionType
            }
            onChange={(value: PermissionType) => {
              if (notification.content_parsed) {
                notification.content_parsed.permission = value;
              }
              setMessages([...messages]);
            }}
            disabled={notification.approval?.status !== APPROVE_STATUS.pending}
            type={
              notification.approval?.status === APPROVE_STATUS.pending
                ? "primary"
                : "default"
            }
          />
        </div>

        {/* 部门标签 */}
        {notification.content_parsed?.resource && (
          <div
            className="flex items-center gap-2 cursor-pointer"
            onClick={() => handleResourceClick(notification)}
          >
            { 
            notification.content_parsed.resource_type === RESOURCE_TYPE.wiki_page ? (<div className="flex-none size-6 rounded flex items-center justify-center bg-[#E6EEFF] text-[#4798F5]">
                <SvgIcon
                  name="doc-detail"
                  className="flex-none"
                />
              </div>) : (<Image
              src={notification.content_parsed.resource.icon}
              width={16}
              height={16}
              preview={false}
            />)
            }
            
            <span className="text-xs text-[#4F5052]">
              {notification.content_parsed.resource.name}
            </span>
          </div>
        )}

        {/* 申请理由 */}
        {notification.content_parsed?.reason && (
          <div className="text-xs text-[#999999] mt-2 break-words">
            申请理由: {notification.content_parsed.reason}
          </div>
        )}
      </div>

      <div className="w-[60px] flex-none">
        {/* 已同意状态 */}
        {notification.approval?.status === APPROVE_STATUS.approved && (
          <div className="mt-2 text-xs text-[#999999]">
            <div className="truncate">
              {notification.approval?.approver_info?.nickname}
            </div>
            已同意
          </div>
        )}

        {/* 已拒绝状态 */}
        {notification.approval?.status === APPROVE_STATUS.rejected && (
          <div className="mt-2 text-xs text-[#999999]">
            <div className="truncate">
              {notification.approval?.approver_info?.nickname}
            </div>
            已拒绝
          </div>
        )}

        {/* 待处理状态 - 带下拉菜单 */}
        {notification.approval?.status === APPROVE_STATUS.pending && (
          <div className="h-7 flex items-center rounded-md bg-[#F5F5F5] overflow-hidden">
            <button
              className="flex-1 text-xs text-[#2563EB]"
              onClick={() => handleApprove(notification)}
            >
              同意
            </button>
            <Dropdown
              menu={{
                items: [
                  {
                    key: "approve",
                    label: (
                      <span className="flex items-center">
                        同意
                        <CheckOutlined className="ml-6 text-[#2563EB]" />
                      </span>
                    ),
                    onClick: () => handleApprove(notification),
                  },
                  {
                    key: "reject",
                    label: "拒绝",
                    onClick: () => handleReject(notification),
                  },
                ],
              }}
              trigger={["click"]}
            >
              <div className="h-7 px-0.5 border-l flex items-center cursor-pointer">
                <DownOutlined className="text-xs" />
              </div>
            </Dropdown>
          </div>
        )}
      </div>
    </>
  );

  // 渲染系统消息内容
  const renderSystemMessage = (notification: RawNotificationItem) => (
    <div className="flex-1 min-w-0">
      <div className="flex items-center gap-1 mb-1">
        {notification.approval?.approver_info && (
          <Typography.Text
            ellipsis={{
              tooltip: notification.approval?.approver_info?.nickname,
            }}
            className="!text-sm !font-medium text-[#1D1E1F]"
          >
            {notification.approval.approver_info.nickname}
          </Typography.Text>
        )}
        <span className="text-sm text-[#1D1E1F] whitespace-nowrap">
          {notification.approval?.status === APPROVE_STATUS.approved
            ? "已通过你的申请"
            : "已拒绝你的申请"}
        </span>
        <RolePopover
          value={
            (notification.content_parsed?.permission ??
              PERMISSION_TYPE.viewer) as PermissionType
          }
          disabled={true}
        />
        <span className="text-sm text-[#1D1E1F] whitespace-nowrap">权限</span>
      </div>

      {/* 资源标签 */}
      {notification.content_parsed?.resource && (
        <div
          className="flex items-center gap-2 cursor-pointer"
          onClick={() => handleResourceClick(notification)}
        >
          <Image
            src={notification.content_parsed.resource.icon}
            width={16}
            height={16}
            preview={false}
          />
          <span className="text-xs text-[#4F5052]">
            {notification.content_parsed.resource.name}
          </span>
        </div>
      )}
    </div>
  );

  useEffect(() => {
    fetchMessages(true);
    // 轮询由 notification store 统一负责（登录后常驻），这里只触发一次即时校正
    void refreshStats();
  }, []);

  useEffect(() => {
    setOffset(0);
    setHasMore(true);
    fetchMessages(true);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [onlyUnread]); // 仅在 onlyUnread 变化时触发，不依赖 fetchMessages 避免循环

  // 外部受控模式（紧凑模式头像弹层）：antd 不会因 open prop 变化回调 onOpenChange，
  // 这里补齐"打开即刷新"，否则只能等到下一个 60s 轮询。
  // fetchMessages(true) 内部已强制 offset=0，不重复重置（否则 loading 时提前返回会留下
  // offset 与 messages 不一致，滚动加载会重复追加）。
  useEffect(() => {
    if (externalOpen !== true) return;
    fetchMessages(true);
    void refreshStats();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [externalOpen]);

  const content = (
    <div className="h-full bg-white rounded-lg shadow-lg flex flex-col">
      {/* 头部 */}
      <div className="flex-none flex items-center justify-between px-4 py-3 border-gray-100">
        <div className="flex items-center gap-3">
          <h3 className="text-base font-medium text-[#1D1E1F]">消息中心</h3>
          {activeTab !== MESSAGE_TYPE.pending && (
            <Checkbox
              checked={onlyUnread}
              onChange={(e) => setOnlyUnread(e.target.checked)}
              className="text-sm text-[#666666]"
            >
              只看未读
            </Checkbox>
          )}
        </div>
        <div className="flex items-center">
          <Tooltip title="清空已读消息">
            <Button
              type="text"
              className="hover:!text-red-500"
              onClick={handleMarkAllRead}
              loading={markAllReadLoading}
            >
              <SvgIcon name="clear" size="16" />
            </Button>
          </Tooltip>
          <Button type="text" icon={<CloseOutlined />} onClick={handleClose} />
        </div>
      </div>

      {/* 标签页 */}
      <div className="flex-none px-5 pb-4 flex flex-wrap gap-2.5 border-gray-100 pt-3">
        {tabs.map((tab) => (
          <button
            key={tab.key}
            className={`px-3 py-1 rounded text-sm font-medium transition-colors relative ${
              activeTab === tab.key
                ? "text-[#2563EB] border-[#2563EB] bg-[#F2F6FF]"
                : "text-[#999999] bg-[#F5F6F8] hover:bg-[#F5F6F8]"
            }`}
            onClick={() => handleTabChange(tab.key)}
          >
            {tab.label}
            {tab.count > 0 && <span className="ml-1">({tab.count})</span>}
          </button>
        ))}
      </div>

      {/* 消息列表 */}
      <div className="flex-1 overflow-hidden">
        <div
          ref={scrollRef}
          className="h-full overflow-y-auto px-2"
          onScroll={handleScroll}
        >
          {filteredMessages.map((notification) => (
            <div
              key={notification.id}
              className="px-4 py-3 rounded-md border-gray-50 hover:bg-[#F5F6F8] transition-colors"
              onMouseEnter={() => handleMessageHover(notification)}
            >
              {/* 时间戳 */}
              <div className="flex items-center gap-1 pb-1">
                <span className="text-xs text-[#999999] whitespace-nowrap">
                  {formatTime(notification.created_time)}
                </span>
                {!notification.is_read && (
                  <div className="w-2 h-2 bg-red-500 rounded-full" />
                )}
              </div>

              <div className="flex items-start gap-2">
                {/* 头像 */}
                <Avatar
                  size={40}
                  src={
                    notification.sender?.avatar ||
                    getPublicPath("/images/default_avatar.png")
                  }
                  className="flex-shrink-0"
                />

                {/* 待处理消息 */}
                {notification.type === MESSAGE_TYPE.pending &&
                  renderPendingMessage(notification)}

                {/* @与评论消息 */}
                {notification.type === MESSAGE_TYPE.mention_comment && (
                  <div className="flex-1 min-w-0"></div>
                )}

                {/* 系统消息 */}
                {notification.type === MESSAGE_TYPE.system &&
                  renderSystemMessage(notification)}
              </div>
            </div>
          ))}

          {/* 加载状态 */}
          {loading && (
            <div className="flex justify-center py-4">
              <LoadingOutlined spin />
            </div>
          )}

          {/* 空状态 */}
          {!loading && filteredMessages.length === 0 && (
            <div className="flex flex-col items-center justify-center py-12 text-center">
              <div className="w-16 h-16 bg-gray-100 rounded-full flex items-center justify-center mb-3">
                <MessageOutlined className="text-2xl text-gray-400" />
              </div>
              <p className="text-sm text-[#999999]">暂无消息</p>
            </div>
          )}
        </div>
      </div>
    </div>
  );

  const isPopoverOpen = externalOpen !== undefined ? externalOpen : isOpen;

  return (
    <Popover
      open={isPopoverOpen}
      content={content}
      trigger={externalOpen !== undefined ? [] : "click"}
      placement="rightBottom"
      arrow={!isMobile}
      getPopupContainer={externalOpen !== undefined ? () => document.body : undefined}
      classNames={{ root: "message-popover" }}
      styles={{ root: { width: isMobile ? "calc(100vw - 24px)" : 425 } }}
      onOpenChange={(visible) => {
        if (externalOpen !== undefined) {
          // 外部控制模式
          if (!visible) {
            onExternalClose?.();
          }
        } else {
          // 内部控制模式 - 同步 isOpen 状态
          setIsOpen(visible);
          if (visible) {
            fetchMessages(true);
            void refreshStats();
          }
        }
      }}
    >
      {children ?? anchor ?? (externalOpen === undefined ? (
        <div
          className="flex items-center justify-center size-6 rounded cursor-pointer hover:bg-[#EDEDED] relative"
        >
          <SvgIcon name="remind" size="18" className="text-[#4F5052]" />
          {unreadCount > 0 && (
            <div className="absolute top-0 right-0 w-1.5 h-1.5 bg-red-500 rounded-full" />
          )}
        </div>
      ) : null)}
    </Popover>
  );
}

export default MessageCenter;
