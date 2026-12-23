import { useEffect, useState } from "react";
import wikiApi from "@/api/modules/wiki";
import type { WikiDocumentQueueCountResponse, WikiDocumentStatus } from "@/api/modules/wiki";

const TTL = 10_000;

export const EMPTY_QUEUE_COUNTS: Record<WikiDocumentStatus, number> = {
  failed: 0,
  pending: 0,
  processing: 0,
  success: 0,
  waiting: 0,
};

type Listener = (data: WikiDocumentQueueCountResponse) => void;

const cache = new Map<string, { data: WikiDocumentQueueCountResponse; at: number }>();
const inflight = new Map<string, Promise<WikiDocumentQueueCountResponse>>();
const subscribers = new Map<string, Set<Listener>>();

function cacheKey(spaceId: string, keyword?: string): string {
  return `${spaceId}|${(keyword ?? "").trim().toLowerCase()}`;
}

function emit(key: string, data: WikiDocumentQueueCountResponse): void {
  subscribers.get(key)?.forEach((listener) => {
    listener(data);
  });
}

function fetchCount(key: string, spaceId: string, keyword?: string): Promise<WikiDocumentQueueCountResponse> {
  const existing = inflight.get(key);
  if (existing) return existing;
  const promise = wikiApi
    .queueDocumentCount({ space_id: spaceId, keyword: keyword || undefined })
    .then((data) => {
      cache.set(key, { data, at: Date.now() });
      emit(key, data);
      return data;
    })
    .finally(() => {
      inflight.delete(key);
    });
  inflight.set(key, promise);
  return promise;
}

/**
 * 队列统计的共享 hook：同一 (space, keyword) 在 TTL 内复用结果，并发请求合并成一次。
 * 侧边栏徽标与队列页表格共用这份数据，避免各自请求一次 /count。
 */
export function useQueueCount(spaceId?: string, keyword?: string, enabled = true): {
  counts: Record<WikiDocumentStatus, number>;
  total: number;
  loaded: boolean;
} {
  const key = spaceId ? cacheKey(spaceId, keyword) : "";
  const [data, setData] = useState<WikiDocumentQueueCountResponse | undefined>(() =>
    key ? cache.get(key)?.data : undefined,
  );

  useEffect(() => {
    if (!enabled || !key || !spaceId) return;
    let active = true;
    const listener: Listener = (next) => {
      if (active) setData(next);
    };
    if (!subscribers.has(key)) subscribers.set(key, new Set());
    subscribers.get(key)?.add(listener);
    const cached = cache.get(key);
    setData(cached?.data);
    if (!cached || Date.now() - cached.at >= TTL) {
      void fetchCount(key, spaceId, keyword).catch(() => undefined);
    }
    return () => {
      active = false;
      subscribers.get(key)?.delete(listener);
    };
  }, [enabled, key, spaceId, keyword]);

  return {
    counts: enabled ? data?.status_counts ?? EMPTY_QUEUE_COUNTS : EMPTY_QUEUE_COUNTS,
    total: enabled ? data?.total ?? 0 : 0,
    loaded: enabled && Boolean(data),
  };
}

/** 供测试重置模块级缓存，避免用例之间互相污染。 */
export function resetQueueCountCache(): void {
  cache.clear();
  inflight.clear();
  subscribers.clear();
}

/** 任务状态变更后让统计失效，下次订阅时重新拉取。 */
export function invalidateQueueCount(spaceId?: string, keyword?: string): void {
  if (!spaceId) return;
  cache.delete(cacheKey(spaceId, keyword));
}
