import { Search, SvgIcon, SafeImage, IconAction } from "@km/shared-components-react";
import { Button, Table, Typography } from "antd";
import type { ColumnsType } from "antd/es/table";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { spacesApi } from "@/api/modules/spaces";
import { transformSpaceList } from "@/api/modules/spaces/transform";
import type { SpaceDisplayItem } from "@/api/modules/spaces/types";
import { VERSION_MODULE } from "@/constants/enterprise";
import { useListState, useVersion } from "@/hooks";
import { t } from "@/locales";
import { confirmDeleteSpace } from "./space-delete";
import InfoSaveDialog, {
	type InfoSaveDialogRef,
} from "./components/InfoSaveDialog";
import SpaceSettingDrawer, {
	type SpaceSettingDrawerRef,
} from "./components/SpaceSettingDrawer";

/**
 * URL 持久化状态（page/pageSize 在请求时换算为 offset/limit）
 */
interface SpaceUrlState {
	page: number;
	pageSize: number;
	name: string;
}

export function SpacePage() {
	const [loading, setLoading] = useState(false);
	const [tableData, setTableData] = useState<SpaceDisplayItem[]>([]);
	const [total, setTotal] = useState(0);
	const infoSaveDialogRef = useRef<InfoSaveDialogRef>(null);
	const settingDrawerRef = useRef<SpaceSettingDrawerRef>(null);
	const createBtnRef = useRef<HTMLButtonElement>(null);
	const deepLinkOpenedRef = useRef(false);
	const [searchParams, setSearchParams] = useSearchParams();

	// 筛选 / 分页状态（URL 持久化）
	const defaultUrlState = useMemo<SpaceUrlState>(
		() => ({
			page: 1,
			pageSize: 10,
			name: "",
		}),
		[],
	);
	const { state, stateRef, updateState } = useListState<SpaceUrlState>(
		defaultUrlState,
		{ enableUrlSync: true, urlPrefix: "space_" },
	);

	const { guard: guardSpaceVersion } = useVersion({
		module: VERSION_MODULE.SPACE_COUNT,
		count: total,
		content: t("version.knowledge_limit"),
	});

	// Load data
	const loadData = useCallback(async () => {
		const current = stateRef.current;
		setLoading(true);
		try {
			const res = await spacesApi.list({
				name: current.name,
				offset: (current.page - 1) * current.pageSize,
				limit: current.pageSize,
				view: "admin",
			});
			setTableData(transformSpaceList(res?.spaces || []));
			setTotal(res?.count || 0);
		} catch (error) {
			console.error("Load space list error:", error);
		} finally {
			setLoading(false);
		}
	}, [stateRef]);

	const refresh = useCallback(
		(reset: boolean = true) => {
			if (reset) {
				updateState({ page: 1 });
			}
			loadData();
		},
		[updateState, loadData],
	);

	// Handle add
	const handleAdd = useCallback(() => {
		if (guardSpaceVersion()) {
			infoSaveDialogRef.current?.open();
		}
	}, [guardSpaceVersion]);

	// Handle view
	const handleView = useCallback((item: SpaceDisplayItem) => {
		settingDrawerRef.current?.open(item);
	}, []);

	// Handle delete
	const handleDelete = useCallback(
		(item: SpaceDisplayItem) => {
			confirmDeleteSpace(item, () => refresh(false));
		},
		[refresh],
	);

	// Table columns
	const columns: ColumnsType<SpaceDisplayItem> = useMemo(
		() => [
			{
				title: t("common.name"),
				dataIndex: "name",
				key: "name",
				// ellipsis 会把 tableLayout 强成 fixed，而 rc-table 仅在 auto 下才写 minWidth，
				// 所以列宽必须用 width（fixed 布局下才会写进 colgroup）
				width: 200,
				ellipsis: { showTitle: false },
				render: (_, record) => (
					<div className="flex items-center gap-2 min-w-0">
						<SafeImage
							src={record.icon}
							className="size-7 flex-none rounded-full"
							alt={record.name}
						/>
						<Typography.Text
							ellipsis={{ tooltip: record.name }}
							className="!block min-w-0"
						>
							{record.name}
						</Typography.Text>
					</div>
				),
			},
			{
				title: t("common.creator"),
				dataIndex: "owner_info",
				key: "owner_info",
				width: 200,
				ellipsis: { showTitle: false },
				render: (_, record) => {
					const creatorName = record.is_default
						? t("space.system")
						: (record.owner_info as any)?.nickname || "--";
					return (
						<div className="flex items-center gap-2 min-w-0">
							{record.is_default ? (
								<div className="size-7 flex-none bg-[#E0EEFF] flex items-center justify-center rounded-full">
									<div className="text-xs text-brand">{t("common.system_avatar")}</div>
								</div>
							) : (
								<SafeImage
									src={(record.owner_info as any)?.avatar || ""}
									className="size-7 flex-none rounded-full"
									alt=""
									kind="user"
								/>
							)}
							<Typography.Text
								ellipsis={{ tooltip: creatorName }}
								className="!block min-w-0"
							>
								{creatorName}
							</Typography.Text>
						</div>
					);
				},
			},
			{
				title: t("created_time"),
				dataIndex: "created_time",
				key: "created_time",
				width: 180,
				render: (time: string) => time || "--",
			},
			{
				title: t("knowledge.name"),
				dataIndex: "library_count",
				key: "library_count",
				width: 120,
			},
			{
				title: t("operation"),
				key: "operation",
				width: 170,
				align: "right",
				render: (_, record) => {
					const isSystemSpace = record.is_default;
					const hasLibraries = record.library_count > 0;

					const deleteDisabled = isSystemSpace || hasLibraries;
					const deleteTitle = isSystemSpace
						? t("space.system_space_delete_tip")
						: hasLibraries
							? t("space.delete_tip", { total: record.library_count })
							: t("action_delete");

					return (
						<div className="flex items-center justify-end gap-1">
							<IconAction
								variant="row"
								title={t("space.setting.title")}
								onClick={() => handleView(record)}
							>
								<SvgIcon name="setting" />
							</IconAction>
							<IconAction
								variant="row"
								title={deleteTitle}
								danger
								disabled={deleteDisabled}
								onClick={() => handleDelete(record)}
							>
								<SvgIcon name="delete" />
							</IconAction>
						</div>
					);
				},
			},
		],
		[t, handleView, handleDelete],
	);

	// 监听 URL 状态变化，重新加载数据
	const stateKey = JSON.stringify(state);
	useEffect(() => {
		loadData();
		// eslint-disable-next-line react-hooks/exhaustive-deps
	}, [stateKey]);

	// 深度链接：?spaceId=xxx&tab=xxx 加载完成后自动打开 Drawer 并切到对应 tab
	useEffect(() => {
		if (deepLinkOpenedRef.current) return;
		const spaceId = searchParams.get("spaceId");
		if (!spaceId || tableData.length === 0) return;
		const target = tableData.find((s) => s.id === spaceId);
		if (!target) return;
		deepLinkOpenedRef.current = true;
		settingDrawerRef.current?.open(target, searchParams.get("tab") || undefined);
		const next = new URLSearchParams(searchParams);
		next.delete("spaceId");
		next.delete("tab");
		setSearchParams(next, { replace: true });
	}, [searchParams, tableData, setSearchParams]);

	return (
		<div className="h-full flex flex-col bg-white px-2 py-5">
			{/* Header */}
			<div className="flex items-center justify-between">
				<div className="flex items-center gap-3">
					<Search
						mode="expanded"
						value={state.name}
						onDebouncedChange={(val) => updateState({ name: val })}
						className="max-w-[268px]"
						placeholder={t("space.search_placeholder")}
					/>
				</div>
				<div className="flex items-center gap-3">
					<Button ref={createBtnRef} type="primary" onClick={handleAdd}>
						{t("action_add")}
					</Button>
				</div>
			</div>

			{/* Table */}
			<div className="flex-1 overflow-y-auto bg-white rounded-lg mt-4">
				<Table
					rowKey="id"
					columns={columns}
					dataSource={tableData}
					loading={loading}
					pagination={{
						current: state.page,
						pageSize: state.pageSize,
						total,
						showTotal: (total) => t("table_footer_text", { total }),
						onChange: (page, pageSize) => {
							if (pageSize !== state.pageSize) {
								updateState({ page: 1, pageSize });
							} else {
								updateState({ page });
							}
						},
					}}
					scroll={{ x: "max-content" }}
					onRow={(record) => ({
						className: "group cursor-pointer",
						onClick: () => handleView(record),
					})}
				/>
			</div>

			{/* Setting Drawer */}
			<SpaceSettingDrawer
				ref={settingDrawerRef}
				onDeleted={() => refresh(true)}
			/>

			{/* Create/Edit Dialog */}
			<InfoSaveDialog ref={infoSaveDialogRef} onRefresh={refresh} />
		</div>
	);
}

export default SpacePage;
