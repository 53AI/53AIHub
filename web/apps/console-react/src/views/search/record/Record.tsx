import { Table, Button, Tag, Tooltip, Select, Spin, message } from "antd";
import { useEffect, useState, useRef } from "react";
import { t } from "@/locales";
import recordApi from "@/api/modules/record";
import { resolveRecordAskerName } from "@/api/modules/record/transform";
import userApi from "@/api/modules/user";
import { SvgIcon, Search, IconAction } from "@km/shared-components-react";
import Detail, { DetailRef } from "../components/detail";
import { SEARCH_TYPE } from "@/api/modules/feedback/types";
import {
    type RecordDisplayItem,
    THINKING_MODE,
    RESPONSE_STATUS,
    KNOWLEDGE_TYPE,
    KNOWLEDGE_TYPE_FILTER,
} from "@/api/modules/record/types";
import { DateRangeFilter } from "@/components/Filter/date-range";
import AskerFilter from "@/components/Filter/Asker";
import { getLastTimeAsDay } from "@km/shared-utils";
import { useExportTask } from "@/hooks/useExportTask";

interface RecordProps {
  agentId?: string | number;
  agentType?: string;
}

export function Record({ agentId }: RecordProps) {
  // 获取默认日期范围的辅助函数
  const getDefaultDateRange = (): [number, number] => {
    const endDate = new Date();
    endDate.setHours(23, 59, 59, 999);
    return [
      new Date(getLastTimeAsDay(7, "YYYY-MM-DD hh:mm", "start")).getTime(),
      endDate.getTime(),
    ];
  };
  const [statisticsDate, setStatisticsDate] =
    useState<[number, number]>(getDefaultDateRange);
  const [detailedDate, setDetailedDate] =
    useState<[number, number]>(getDefaultDateRange);

  const [recordListValues, setRecordListValues] = useState({
    total_questions: "---",
    no_search_results: "---",
    quick_answers: "---",
    deep_thinking: "---",
    web_search_count: "---",
  });

  const [detailedForm, setDetailedForm] = useState({
    start_time: null as number | null,
    end_time: null as number | null,
    keyword: "",
    uid: null as string | null,
    thinking_mode: 0,
    response_status: 0,
    knowledge_type: KNOWLEDGE_TYPE_FILTER.ALL as number | string,
    offset: 0,
    limit: 10,
  });

  const [tableData, setTableData] = useState<RecordDisplayItem[]>([]);
  const [tableTotal, setTableTotal] = useState(0);
  const [tableLoading, setTableLoading] = useState(false);
  const detailRef = useRef<DetailRef>(null);
  const [isCleared, setIsCleared] = useState(false);
  const userListRef = useRef<Record<number, string>>({});
  const [isClearIconAvailable, setIsClearIconAvailable] = useState(false);
  const [askerClearKey, setAskerClearKey] = useState(0);
  const { exporting, startExport } = useExportTask();

  // 按当前筛选条件导出全部问答数据
  const handleExport = () => {
    if (!tableTotal) {
      message.info(t("search-export.no_data"));
      return;
    }
    startExport({
      type: "data",
      agent_id: String(agentId ?? ""),
      uid: detailedForm.uid ?? undefined,
      filters: {
        keyword: detailedForm.keyword || undefined,
        thinking_mode: detailedForm.thinking_mode || undefined,
        response_status: detailedForm.response_status || undefined,
        knowledge_type:
          detailedForm.knowledge_type && detailedForm.knowledge_type !== 0
            ? String(detailedForm.knowledge_type)
            : undefined,
        start_date: detailedDate[0],
        end_date: detailedDate[1],
      },
    });
  };

  // 获取统计数据、数据统计时间
  const loadRecordStats = async (dates = statisticsDate) => {
    if (!dates || dates.length === 0) return;
    const recordStats = await recordApi.getMessageStats({
      start_date: Math.floor(dates[0] / 1000),
      end_date: Math.floor(dates[1] / 1000),
      agent_id: agentId || undefined,
    });
    setRecordListValues({
      total_questions: recordStats.total_questions,
      no_search_results: recordStats.no_search_results,
      quick_answers: recordStats.quick_answers,
      deep_thinking: recordStats.deep_thinking,
      web_search_count: recordStats.web_search_count,
    });
  };

  // 获取记录列表
  const loadRecordList = async (form = detailedForm, dates = detailedDate) => {
    setTableLoading(true);
    try {
      const list = await recordApi.getMessageList({
        ...form,
        start_date: dates[0],
        end_date: dates[1],
        keyword: form.keyword || null,
        agent_id: agentId || undefined,
        thinking_mode: form.thinking_mode === 0 ? null : form.thinking_mode,
        response_status:
          form.response_status === 0 ? null : form.response_status,
        knowledge_type: form.knowledge_type === 0 ? null : form.knowledge_type,
      });
      setTableData(
        list.messages.map((item) => {
          return {
            ...item,
            nickname: resolveRecordAskerName(item, userListRef.current),
          };
        }),
      );
      setTableTotal(list.total);
    } finally {
      setTableLoading(false);
    }
  };

  const onRefresh = (newForm = detailedForm, dates = detailedDate) => {
    setDetailedForm({ ...newForm, offset: 0 });
    loadRecordList({ ...newForm, offset: 0 }, dates);
  };

  const handleFilterChange = (newForm = detailedForm, dates = detailedDate) => {
    setIsClearIconAvailable(true);
    onRefresh(newForm, dates);
  };

  const handleSizeChange = (size: number) => {
    const newForm = { ...detailedForm, limit: size, offset: 0 };
    setDetailedForm(newForm);
    loadRecordList(newForm);
  };

  const handleCurrentChange = (page: number) => {
    const newForm = {
      ...detailedForm,
      offset: (page - 1) * detailedForm.limit,
    };
    setDetailedForm(newForm);
    loadRecordList(newForm);
  };

  const handleClear = () => {
    if (!isClearIconAvailable) return;
    const newDates = getDefaultDateRange();
    const newForm = {
      start_time: null,
      end_time: null,
      keyword: "",
      uid: null,
      thinking_mode: 0,
      response_status: 0,
      knowledge_type: 0,
      offset: 0,
      limit: 10,
    };
    setDetailedDate(newDates);
    setDetailedForm(newForm);
    setAskerClearKey((key) => key + 1);
    setIsCleared(true);
    setIsClearIconAvailable(false);
    loadRecordList(newForm, newDates);
  };

  const handleChangeRecordType = (type: string) => {
    if (type !== "total_questions") {
      setIsClearIconAvailable(true);
    }
    const newDates = [...statisticsDate] as [number, number];
    const newForm = {
      ...detailedForm,
      keyword: "",
      thinking_mode: 0,
      response_status: 0,
      knowledge_type: 0,
      offset: 0,
      limit: 10,
    };
    if (type === "no_search_results") {
      newForm.response_status = RESPONSE_STATUS.REFUSED;
    }
    if (type === "quick_answers") {
      newForm.thinking_mode = THINKING_MODE.QUICK_ANSWER;
    }
    if (type === "deep_thinking") {
      newForm.thinking_mode = THINKING_MODE.DEEP_THINKING;
    }
    if (type === "web_search") {
      newForm.knowledge_type = KNOWLEDGE_TYPE.WEB;
    }
    setDetailedForm(newForm);
    setIsCleared(true);
    setDetailedDate(newDates);
    loadRecordList(newForm, newDates);
  };

  // 详情
  const handleOpenDetail = (index: number) => {
    detailRef.current?.open({
      index,
      tableData,
      type: SEARCH_TYPE.RECORD,
    });
  };

  // 会话内相邻消息（按 message id 游标）：详情抽屉的「加载上一条 / 下一条」用，每次只取 1 条，不拉整段会话
  const loadNeighborRecord = async (
    record: RecordDisplayItem,
    direction: "prev" | "next",
  ): Promise<RecordDisplayItem | null> => {
    // 缺会话 id 或消息 id 时无法定位相邻消息（如接口未返回 conversation_id），直接返回空
    if (!record?.id || !record?.conversation_id) return null;
    const neighbor = await recordApi.getNeighborMessage({
      conversation_id: record.conversation_id,
      message_id: record.id,
      direction,
    });
    if (!neighbor) return null;
    return {
      ...neighbor,
      nickname: resolveRecordAskerName(neighbor, userListRef.current),
    };
  };

  const onRowClick = (row: RecordDisplayItem) => {
    const index = tableData.findIndex((item) => item.id === row.id);
    if (index !== -1) {
      handleOpenDetail(index);
    }
  };

  const loadInternalUser = async () => {
    const { list = [] } = await userApi.fetch_internal_user({
      status: -1,
      offset: 0,
      limit: 999,
    });
    const userMap: Record<number, string> = {};
    list.forEach((item: any) => {
      userMap[item.user_id] = item.nickname;
    });
    userListRef.current = userMap;
  };

  useEffect(() => {
    loadInternalUser().then(() => {
      loadRecordStats();
      loadRecordList();
    });
  }, []);

  const columns = [
    {
      title: t("search-record.question"),
      dataIndex: "original_question",
      key: "original_question",
      ellipsis: true,
    },
    {
      title: t("search-record.thinking_way"),
      dataIndex: "thinking_mode_value",
      key: "thinking_mode_value",
      ellipsis: true,
    },
    {
      title: t("search-record.model"),
      dataIndex: "model_name",
      key: "model_name",
      ellipsis: true,
    },
    {
      title: t("search-record.answer_status"),
      dataIndex: "response_status_value",
      key: "response_status_value",
      ellipsis: true,
      render: (text: string, row: RecordDisplayItem) => (
        <Tag
          color={
            row.response_status === RESPONSE_STATUS.NORMAL ? "default" : "error"
          }
        >
          {text}
        </Tag>
      ),
    },
    {
      title: t("search-record.knowledge_scope"),
      dataIndex: "knowledge_type_value",
      key: "knowledge_type_value",
      ellipsis: true,
    },
    {
      title: t("search-record.quoted_count"),
      dataIndex: "citation_count",
      key: "citation_count",
      ellipsis: true,
    },
    {
      title: t("search-record.user"),
      dataIndex: "nickname",
      key: "nickname",
      ellipsis: true,
    },
    {
      title: t("search-record.time"),
      dataIndex: "updated_time",
      key: "updated_time",
      ellipsis: true,
    },
    {
      title: t("operation"),
      key: "operation",
      align: "right" as const,
      width: 60,
      render: (_: any, __: RecordDisplayItem, index: number) => (
        <IconAction
          variant="row"
          title={t("search-record.detail")}
          onClick={() => handleOpenDetail(index)}
        >
          <SvgIcon name="view" />
        </IconAction>
      ),
    },
  ];

  const recordListArray = [
    {
      type: "total_questions",
      label: t("search-record.total_count"),
      bg: "#C2F2D5",
      svg: "search-count",
      tip: t("search-record.search_count_tip"),
      value: recordListValues.total_questions,
      unit: t("search-record.total_count_unit"),
    },
    {
      type: "no_search_results",
      label: t("search-record.no_content"),
      bg: "#FFEBEB",
      svg: "no-content",
      tip: t("search-record.no_content_tip"),
      value: recordListValues.no_search_results,
      unit: t("search-record.total_count_unit"),
    },
    {
      type: "quick_answers",
      label: t("search-record.quick_answer"),
      bg: "#E0EAFF",
      svg: "quick-answer",
      tip: t("search-record.quick_answer_tip"),
      value: recordListValues.quick_answers,
      unit: t("search-record.total_count_unit"),
    },
    {
      type: "deep_thinking",
      label: t("search-record.deep_think"),
      bg: "#FFE5B0",
      svg: "deep-think",
      tip: t("search-record.deep_think_tip"),
      value: recordListValues.deep_thinking,
      unit: t("search-record.total_count_unit"),
    },
    {
      type: "web_search",
      label: t("search-record.web_search_count"),
      bg: "#E6E1FF",
      svg: "globe",
      tip: t("search-record.web_search_count_tip"),
      value: recordListValues.web_search_count,
      unit: t("search-record.total_count_unit"),
    },
  ];

  return (
    <div className="h-full overflow-y-auto">
      <div className="flex justify-between items-center">
        <div>
          <span className="text-lg">{t("search-record.statistics")}</span>
        </div>
        <div className="flex-none">
          <DateRangeFilter
            value={statisticsDate}
            valueFormat={(date: Date) => new Date(date).getTime()}
            onChange={(val) => {
              const newDates = val as [number, number];
              setStatisticsDate(newDates);
              loadRecordStats(newDates);
            }}
          />
        </div>
      </div>
      <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-5 gap-4 mt-5">
        {recordListArray.map((item) => (
          <div
            key={item.type}
            className="bg-white border border-gray-100 p-4 flex flex-col rounded-xl cursor-pointer hover:shadow-lg hover:border-transparent transition-all duration-200"
            onClick={() => handleChangeRecordType(item.type)}
          >
            <div className="flex items-center">
              <div
                className="w-10 h-10 shrink-0 rounded-full flex justify-center items-center"
                style={{ backgroundColor: item.bg }}
              >
                <SvgIcon name={item.svg} />
              </div>
              <span className="ml-2 mr-1 text-primary text-sm font-medium truncate">
                {item.label}
              </span>
              <Tooltip title={item.tip}>
                <span className="cursor-help shrink-0">
                  <SvgIcon name="tip" color="#b6b5b5" width="12px" />
                </span>
              </Tooltip>
            </div>
            <div className="mt-4 flex items-baseline gap-1">
              <span className="text-2xl font-semibold text-gray-900">
                {item.value}
              </span>
              <span className="text-sm text-gray-500">{item.unit}</span>
            </div>
          </div>
        ))}
      </div>
      <div className="mt-8 text-lg">{t("search-record.detail")}</div>
      <div className="mt-5">
        <div className="flex items-center gap-2 mb-4">
          <div className="flex-none">
            <DateRangeFilter
              value={detailedDate}
              isCleared={isCleared}
              valueFormat={(date: Date) => new Date(date).getTime()}
              onChange={(val) => {
                if (val && val.length === 2) {
                  const newDates = val as [number, number];
                  setDetailedDate(newDates);
                  handleFilterChange(detailedForm, newDates);
                } else {
                  // 清空时重置为默认日期范围并触发查询
                  setDetailedDate(getDefaultDateRange());
                  handleFilterChange(detailedForm, getDefaultDateRange());
                }
              }}
            />
          </div>
          <Search
            mode="expanded"
            value={detailedForm.keyword}
            placeholder={t("search-record.search_question")}
            className="w-[240px]"
            onDebouncedChange={(val) => {
              const newForm = { ...detailedForm, keyword: val };
              setDetailedForm(newForm);
              handleFilterChange(newForm, detailedDate);
            }}
          />
          <AskerFilter
            clearKey={askerClearKey}
            onChange={(uid) => {
              const newForm = { ...detailedForm, uid };
              setDetailedForm(newForm);
              handleFilterChange(newForm);
            }}
          />
          <Select
            value={detailedForm.thinking_mode}
            className="flex-none min-w-[180px]"
            allowClear
            onChange={(val) => {
              const newForm = { ...detailedForm, thinking_mode: val || 0 };
              setDetailedForm(newForm);
              handleFilterChange(newForm);
            }}
            prefix={
              <span className="text-placeholder">
                {t("search-record.thinking_way") + ":"}
              </span>
            }
          >
            <Select.Option value={0}>{t("search-record.all")}</Select.Option>
            <Select.Option value={THINKING_MODE.QUICK_ANSWER}>
              {t("search-record.quick_answer")}
            </Select.Option>
            <Select.Option value={THINKING_MODE.DEEP_THINKING}>
              {t("search-record.deep_think")}
            </Select.Option>
          </Select>
          <Select
            value={detailedForm.response_status}
            className="flex-none min-w-[180px]"
            allowClear
            onChange={(val) => {
              const newForm = { ...detailedForm, response_status: val || 0 };
              setDetailedForm(newForm);
              handleFilterChange(newForm);
            }}
            prefix={
              <span className="text-placeholder">
                {t("search-record.answer_status") + ":"}
              </span>
            }
          >
            <Select.Option value={0}>{t("search-record.all")}</Select.Option>
            <Select.Option value={RESPONSE_STATUS.NORMAL}>
              {t("search-record.normal")}
            </Select.Option>
            <Select.Option value={RESPONSE_STATUS.REFUSED}>
              {t("search-record.refused")}
            </Select.Option>
          </Select>
          <Select
            value={detailedForm.knowledge_type}
            className="flex-none min-w-[180px]"
            allowClear
            onChange={(val) => {
              const newForm = { ...detailedForm, knowledge_type: val || 0 };
              setDetailedForm(newForm);
              handleFilterChange(newForm);
            }}
            prefix={
              <span className="text-placeholder">
                {t("search-record.knowledge_scope") + ":"}
              </span>
            }
          >
            <Select.Option value={KNOWLEDGE_TYPE_FILTER.ALL}>
              {t("search-record.all")}
            </Select.Option>
            <Select.Option value={KNOWLEDGE_TYPE_FILTER.SPECIFIED_CONTENT}>
              {t("search-record.specified_content")}
            </Select.Option>
            <Select.Option value={KNOWLEDGE_TYPE.KNOWLEDGE_BASE}>
              {t("search-record.knowledge_doc")}
            </Select.Option>
            <Select.Option value={KNOWLEDGE_TYPE.DYNAMIC_KNOWLEDGE}>
              {t("module.dynamic_knowledge")}
            </Select.Option>
            <Select.Option value={KNOWLEDGE_TYPE.DOC_PLUS_DYNAMIC}>
              {t("search-record.doc_plus_dynamic")}
            </Select.Option>
            <Select.Option value={KNOWLEDGE_TYPE.DOC_PLUS_GRAPH}>
              {t("search-record.doc_plus_graph")}
            </Select.Option>
            <Select.Option value={KNOWLEDGE_TYPE.DOC_PLUS_DYNAMIC_PLUS_GRAPH}>
              {t("search-record.doc_plus_dynamic_plus_graph")}
            </Select.Option>
            <Select.Option value={KNOWLEDGE_TYPE.WEB}>
              {t("search-record.online_search")}
            </Select.Option>
          </Select>
          <Button
            className="border-none px-3"
            type={isClearIconAvailable ? "primary" : "default"}
            disabled={!isClearIconAvailable}
            onClick={handleClear}
          >
            <SvgIcon name="clear" width="16px" />
          </Button>
          <Button
            className="flex-none"
            icon={<SvgIcon name="download-one" width="16px" />}
            loading={exporting}
            disabled={!tableTotal}
            onClick={handleExport}
          >
            {t("search-export.export")}
          </Button>
        </div>
        <Spin spinning={tableLoading}>
          <div className="flex-1 overflow-y-auto bg-white rounded-lg mt-4">
            <Table
              dataSource={tableData}
              style={{ width: "100%" }}
              onRow={(record) => ({
                className: "group cursor-pointer",
                onClick: () => onRowClick(record),
              })}
              pagination={{
                total: tableTotal,
                pageSize: detailedForm.limit,
                current:
                  Math.floor(detailedForm.offset / detailedForm.limit) + 1,
                showQuickJumper: true,
                showTotal: (total) => t("table_footer_text", { total }),
                onChange: (page, pageSize) => {
                  handleCurrentChange(page);
                  if (pageSize !== detailedForm.limit) {
                    handleSizeChange(pageSize);
                  }
                },
              }}
              columns={columns}
              rowKey="id"
            />
          </div>
        </Spin>
      </div>
      <Detail ref={detailRef} loadNeighborRecord={loadNeighborRecord} />
    </div>
  );
}

export default Record;
