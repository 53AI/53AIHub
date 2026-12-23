import {
  useState,
  useEffect,
  useImperativeHandle,
  forwardRef,
  useRef,
  useMemo,
} from "react";
import { Checkbox, Switch, Button, Slider, message, Spin } from "antd";
import { DeleteOutlined } from "@ant-design/icons";
import { SafeImage, SvgIcon } from "@km/shared-components-react";
import { t } from "@/locales";
import agentsApi from "@/api/modules/agents/index";
import { AGENT_USAGES } from "@/constants/agent";
import { transformAgentInfo } from "@/api/modules/agents/transform";
import type { AgentInfo } from "@/api/modules/agents/index";
import groupApi from "@/api/modules/group";
import platformSettingsApi from "@/api/modules/platform-settings";
import { transformPlatformSetting } from "@/api/modules/platform-settings/transform";
import type { PlatformSetting } from "@/api/modules/platform-settings/types";
import promptApi from "@/api/modules/prompt";
import skillApi from "@/api/modules/skill";
import { SkillPicker } from "@/components/SkillPicker";
import { GROUP_TYPE } from "@/constants/group";
import { MODEL_USE_TYPE } from "@/constants/platform/config";
import { useEnterpriseStore } from "@/stores/modules/enterprise";
import ModelSelectPopover, { supportsConfiguredModelsWebSearch, supportsModelWebSearch } from "@/components/Model/select-popover";
import type { ModelOption } from "@/components/Model/select";
import { loadModels } from "@/components/Model/index";
import SelectPlus from "@/components/SelectPlus";
import QuickerDialog, { QuickerDialogRef } from "./components/QuickerDialog";
import SlideDialog, { SlideDialogRef } from "./components/SlideDialog";
import { deepCopy, assign } from "@/utils";

/** 定时研究智能体最多挂载技能数，与 workbench 保持一致 */
const MAX_SKILLS_COUNT = 6;

/** 研究任务强制使用的内置技能，研究智能体必须挂载且不可移除 */
const RESEARCH_REQUIRED_SKILL_NAME = 'continuous-research';

/** 计算技能绑定差异：按 skill_library_id 区分待新增与待删除 */
export const diffSkillChanges = (
  current: any[],
  initial: any[],
): { toAdd: any[]; toDelete: any[] } => {
  const key = (s: any) => s.skill_library_id || s.id;
  return {
    toAdd: current.filter((s) => !initial.some((i) => key(i) === key(s))),
    toDelete: initial.filter((i) => !current.some((s) => key(s) === key(i))),
  };
};

export interface ChatSettingRef {
  handleStatusChange: (enable: boolean) => void;
}

interface ChatSettingProps {
  agentUsage?: number; // 当前场景的 agent_usage，默认 KM_FILE_CHAT（知识库）
  onAgentChange?: (agent: AgentInfo) => void;
  onLoading?: (loading: boolean) => void;
}

const RERANKING_MODE = {
  WEIGHTED_SCORE: "weighted_score",
  RERANKING_MODEL: "reranking_model",
};

const getDefaultSettings = (enterpriseName: string, agentUsage: number) => ({
  name: "",
  logo: "",
  description: "",
  model: "",
  enable: true,
  agent_type: 0,
  channel_type: 0,
  prompt: "",
  sort: 0,
  configs: {
    completion_params: {
      temperature: 0.2,
      top_p: 0.75,
      presence_penalty: 0.5,
      frequency_penalty: 0.5,
    },
  },
  custom_config: {
    agent_type: "prompt",
    provider_id: 0,
    channel_id: 0,
    channel_config: {},
    file_parse: { enable: false },
    image_parse: { enable: false },
    agent_mode: "chat",
  },
  settings: {
    opening_statement: t("search.botchat_greeting", { name: enterpriseName }),
    suggested_questions: [],
    out_of_range_reply: {
      enable: false,
      reply: t("search.out_of_scope"),
    },
    rerank_config: {
      fulltext: false,
      hybrid: false,
      rerank_model: RERANKING_MODE.RERANKING_MODEL,
      score_threshold: 0.8,
      top_k: 10,
      vector: true,
      rerank_channel_id: 0,
      rerank_model_name: "",
      reranking_enable: false,
      score_threshold_enabled: false,
      weights: {
        keyword_setting: {
          keyword_weight: 1,
        },
        vector_setting: {
          vector_weight: 0,
        },
      },
    },
    question_rewrite_config: {
      enable: false,
    },
    web_search_setting: {
      enable: false,
      source_type: "api",
      platform_setting_id: "",
      platform_key: "",
      top_k: 20,
    },
    generate_summary: {
      enable: false,
    },
    generate_suggested_questions: {
      enable: false,
    },
    fast_reasoning_config: {
      enable: true,
      channel_id: 0,
      channel_type: 0,
      model_name: "",
      temperature: 0.7,
    },
    deep_thinking_config: {
      enable: false,
      channel_id: 0,
      channel_type: 0,
      model_name: "",
      temperature: 0.7,
    },
  },
  agent_usage: agentUsage,
});

export const ChatSetting = forwardRef<ChatSettingRef, ChatSettingProps>(
  ({ agentUsage = AGENT_USAGES.KM_FILE_CHAT, onAgentChange, onLoading }, ref) => {
    const isResearchAgent = agentUsage === AGENT_USAGES.RESEARCH;
    const enterpriseStore = useEnterpriseStore();
    const [isLoading, setIsLoading] = useState(false);
    const [agent, setAgent] = useState<AgentInfo | null>(null);
    const [form, setForm] = useState<any>({});
    const [bochaSetting, setBochaSetting] = useState<PlatformSetting | null>(
      null,
    );

    const [quickGroup, setQuickGroup] = useState<any>(null);
    const [quickCommandList, setQuickCommandList] = useState<any[]>([]);
    const [slideGroup, setSlideGroup] = useState<any>(null);
    const [slideCommandList, setSlideCommandList] = useState<any[]>([]);
    // 定时研究智能体挂载的内置技能：current 当前选择，initial 已保存绑定
    const [skills, setSkills] = useState<any[]>([]);
    const [initialSkills, setInitialSkills] = useState<any[]>([]);
    // 研究任务强制技能，单独展示为只读锁定卡，不参与增删
    const [lockedSkill, setLockedSkill] = useState<any | null>(null);
    const handleSkillRemove = (skillLibraryId: string | number) => {
      setSkills((prev: any[]) =>
        prev.filter((s) => (s.skill_library_id || s.id) !== skillLibraryId),
      );
    };
    const [searchOptions, setSearchOptions] = useState<any[]>([]);
    const [modelOptions, setModelOptions] = useState<ModelOption[]>([]);

    const quickerDialogRef = useRef<QuickerDialogRef>(null);
    const slideDialogRef = useRef<SlideDialogRef>(null);

    useEffect(() => {
      onLoading?.(isLoading);
    }, [isLoading, onLoading]);

    const fastReasoningValue = useMemo(() => {
      const { channel_id, model_name, channel_type } =
        form.settings?.fast_reasoning_config || {};
      return channel_id && model_name && channel_type
        ? `${channel_id}_53aikm_${model_name}_53aikm_${channel_type}`
        : "";
    }, [form.settings?.fast_reasoning_config]);

    const deepThinkingValue = useMemo(() => {
      const { channel_id, model_name, channel_type } =
        form.settings?.deep_thinking_config || {};
      return channel_id && model_name && channel_type
        ? `${channel_id}_53aikm_${model_name}_53aikm_${channel_type}`
        : "";
    }, [form.settings?.deep_thinking_config]);

    const searchValue = useMemo(() => {
      const setting = form.settings?.web_search_setting || {};
      if (setting.source_type === "model") return "model";
      return setting.platform_setting_id &&
        setting.platform_key &&
        bochaSetting?.id === setting.platform_setting_id
        ? `${setting.platform_setting_id}_53aikm_${setting.platform_key}`
        : "";
    }, [form.settings?.web_search_setting, bochaSetting]);

    const getFastReasoningValue = () => fastReasoningValue;
    const getDeepThinkingValue = () => deepThinkingValue;
    const getSearchValue = () => searchValue;

    const fastModelConfig = form.settings?.fast_reasoning_config || {};
    const fastModelOption = modelOptions.find(
      (option) => option.value === `${fastModelConfig.channel_id}_53aikm_${fastModelConfig.model_name}`,
    );
    const fastModelSupportsSearch = supportsModelWebSearch(fastModelOption);
    const deepModelConfig = form.settings?.deep_thinking_config || {};
    const deepModelOption = modelOptions.find(
      (option) => option.value === `${deepModelConfig.channel_id}_53aikm_${deepModelConfig.model_name}`,
    );
    const deepModelSupportsSearch = supportsModelWebSearch(deepModelOption);
    const configuredModelsSupportWebSearch = supportsConfiguredModelsWebSearch(
      fastModelSupportsSearch,
      deepModelConfig.enable === true,
      deepModelSupportsSearch,
    );

    useEffect(() => {
      let active = true;
      loadModels(MODEL_USE_TYPE.REASONING)
        .then((channels) => {
          if (active) setModelOptions(channels.flatMap((channel) => channel.options || []));
        })
        .catch(console.error);
      return () => {
        active = false;
      };
    }, []);

    const setFastReasoningValue = (value: string) => {
      if (!value) return;
      const [channel_id, model_name, channel_type] = value.split("_53aikm_");
      setForm((prev: any) => ({
        ...prev,
        settings: {
          ...prev.settings,
          fast_reasoning_config: {
            ...prev.settings.fast_reasoning_config,
            channel_id: Number(channel_id),
            model_name,
            channel_type: Number(channel_type),
          },
        },
      }));
    };

    const setDeepThinkingValue = (value: string) => {
      if (!value) return;
      const [channel_id, model_name, channel_type] = value.split("_53aikm_");
      setForm((prev: any) => ({
        ...prev,
        settings: {
          ...prev.settings,
          deep_thinking_config: {
            ...prev.settings.deep_thinking_config,
            channel_id: Number(channel_id),
            model_name,
            channel_type: Number(channel_type),
          },
        },
      }));
    };

    const setSearchValue = (value: string) => {
      if (!value) return;
      const [platform_setting_id, platform_key] = value.split("_53aikm_");
      setForm((prev: any) => ({
        ...prev,
        settings: {
          ...prev.settings,
          web_search_setting: {
            ...prev.settings.web_search_setting,
            source_type: value === "model" ? "model" : "api",
            platform_setting_id: value === "model" ? "" : platform_setting_id,
            platform_key: value === "model" ? "" : platform_key,
          },
        },
      }));
    };

    useImperativeHandle(ref, () => ({
      handleStatusChange: async (enable: boolean) => {
        if (agent?.agent_id) {
          await agentsApi.status(agent.agent_id, { enable });
          const updatedAgent = { ...agent, enable };
          setAgent(updatedAgent);
          setForm((prev: any) => ({ ...prev, enable }));
          onAgentChange?.(updatedAgent);
          message.success(
            enable ? t("action_enable_success") : t("action_disable_success"),
          );
        }
      },
    }));

    const loadModelList = async (agentId: number, currentForm: any) => {
      const result = await agentsApi.models.list(agentId);
      const models = result.agent_models;
      const fastModels = models.find(
        (item: any) => !item.model_meta?.deep_thinking,
      );
      const deepModels = models.find(
        (item: any) => item.model_meta?.deep_thinking,
      );
      if (fastModels) {
        setForm((prev: any) => ({
          ...prev,
          settings: {
            ...prev.settings,
            fast_reasoning_config: {
              ...prev.settings.fast_reasoning_config,
              channel_id: fastModels.channel_id,
              model_name: fastModels.model,
              channel_type: fastModels.channel_type,
            },
          },
        }));
      }
      if (deepModels) {
        setForm((prev: any) => ({
          ...prev,
          settings: {
            ...prev.settings,
            deep_thinking_config: {
              ...prev.settings.deep_thinking_config,
              channel_id: deepModels.channel_id,
              model_name: deepModels.model,
              channel_type: deepModels.channel_type,
            },
          },
        }));
      }
    };

    const loadQuickCommandList = async () => {
      const result = await groupApi.list({
        params: { group_type: GROUP_TYPE.KM_FILE_CHAT_QUICK_COMMAND },
      });
      if (result.length > 0) {
        setQuickGroup(result[0]);
        const promptResult = await promptApi.list({
          params: { group_id: result[0].group_id, limit: 100 },
        });
        setQuickCommandList(promptResult.list);
      }
    };

    const loadSlideCommandList = async () => {
      const result = await groupApi.list({
        params: { group_type: GROUP_TYPE.KM_FILE_CHAT_SLIDE_COMMAND },
      });
      if (result.length > 0) {
        setSlideGroup(result[0]);
        const promptResult = await promptApi.list({
          params: { group_id: result[0].group_id, limit: 100 },
        });
        setSlideCommandList(promptResult.list);
      }
    };

    const loadBochaSetting = async () => {
      const result = await platformSettingsApi.find({
        platform_key: "bochaai",
      });
      if (result && result.length > 0) {
        const setting = transformPlatformSetting(result[0]);
        setBochaSetting(setting);
        setSearchOptions([
          {
            label: t("search.bocha"),
            value: `${result[0].id}_53aikm_bochaai`,
            icon: window.$getRealPath?.({ url: "/images/tools/bocha.png" }),
          },
        ]);
      }
    };

    const modelsSave = async (agentId: number, currentForm: any) => {
      const fastConfig = currentForm.settings?.fast_reasoning_config;
      const deepConfig = currentForm.settings?.deep_thinking_config;
      const modelList = [];
      if (
        fastConfig?.enable &&
        fastConfig.channel_id &&
        fastConfig.model_name
      ) {
        modelList.push({
          channel_id: fastConfig.channel_id,
          channel_type: fastConfig.channel_type,
          model: fastConfig.model_name,
        });
      }
      if (
        deepConfig?.enable &&
        deepConfig.channel_id &&
        deepConfig.model_name
      ) {
        modelList.push({
          channel_id: deepConfig.channel_id,
          channel_type: deepConfig.channel_type,
          model: deepConfig.model_name,
        });
      }
      if (modelList.length) {
        await agentsApi.models.batch({
          agent_id: agentId,
          models: modelList,
        });
      }
    };

    const handleQuickCommandManage = () => {
      if (!quickGroup?.group_id) return;
      quickerDialogRef.current?.open(quickGroup, quickCommandList);
    };

    const handleSlideCommandManage = () => {
      if (!slideGroup?.group_id) return;
      slideDialogRef.current?.open(slideGroup, slideCommandList);
    };

    const handleSave = async (noverify = false, formData?: any) => {
      const data = deepCopy(formData || form);
      // 模型配置快照：研究智能体只保留一个模型，关闭深度思考，
      // 避免 modelsSave 把旧的 deep 配置再提交一次。
      const settingsSnapshot = deepCopy(data.settings || {});
      if (isResearchAgent) {
        if (data.settings?.deep_thinking_config) {
          data.settings.deep_thinking_config.enable = false;
        }
        if (settingsSnapshot.deep_thinking_config) {
          settingsSnapshot.deep_thinking_config.enable = false;
        }
      }

      // 研究智能体的挂载技能与模型配置无关，先于模型校验提交，
      // 避免快/深思考未配模型时早退导致技能绑定丢失。
      if (isResearchAgent && data.agent_id) {
        const { toAdd, toDelete } = diffSkillChanges(skills, initialSkills);
        for (const skill of toAdd) {
          const libraryId = skill.skill_library_id || skill.id;
          if (libraryId) {
            await skillApi.addAgentBuiltinSkill(data.agent_id, String(libraryId));
          }
        }
        for (const skill of toDelete) {
          if (skill.binding_id) {
            await skillApi.deleteAgentBuiltinSkill(data.agent_id, String(skill.binding_id));
          }
        }
        setInitialSkills(skills);
      }

      if (!noverify) {
        const fastValue = getFastReasoningValue().split("_53aikm_");
        if (data.settings.fast_reasoning_config?.enable) {
          if (fastValue.length !== 3) {
            message.error(
              t("form_select_placeholder") + t("model.fast_reasoning"),
            );
            return;
          }
        }

        if (data.settings.deep_thinking_config?.enable) {
          const deepValue = getDeepThinkingValue().split("_53aikm_");
          if (deepValue.length !== 3) {
            message.error(
              t("form_select_placeholder") + t("model.deep_thinking"),
            );
            return;
          }
        }

        if (!getSearchValue() && data.settings.web_search_setting?.enable) {
          message.error(t("search.select_web_search"));
          return;
        }

        if (
          data.settings.web_search_setting?.enable &&
          data.settings.web_search_setting.source_type === "model" &&
          !configuredModelsSupportWebSearch
        ) {
          message.error("当前启用的快思考或深度思考模型不支持模型自带联网搜索，请更换模型或选择 API 搜索");
          return;
        }
      }

      const fastConfig = form.settings?.fast_reasoning_config;
      if (fastConfig?.channel_id && fastConfig?.model_name) {
        data.channel_type = fastConfig.channel_type;
        data.model = fastConfig.model_name;
      } else {
        data.model = "deepseek-chat";
      }

      data.configs = JSON.stringify(data.configs);
      data.tools = JSON.stringify(data.tools);
      data.use_cases = JSON.stringify(data.use_cases);
      data.custom_config = JSON.stringify(data.custom_config);
      data.settings = JSON.stringify(data.settings);

      let agent_id = 0;
      if (form.agent_id) {
        agent_id = form.agent_id;
        await agentsApi.update(form.agent_id, data);
        message.success(t("action_save_success"));
      } else {
        const result = await agentsApi.create(data);
        agent_id = result.agent_id;
        setForm((prev: any) => ({ ...prev, agent_id }));
      }
      await modelsSave(agent_id, { ...form, settings: settingsSnapshot });
    };

    const loadData = async () => {
      setIsLoading(true);
      try {
        const DEFAULT_SETTINGS = getDefaultSettings(
          enterpriseStore.info?.name || "",
          agentUsage,
        );
        const result = await agentsApi.list({
          agent_usages: agentUsage,
        });
        const agentChat = result.agents.find(
          (a: any) => a.agent_usage === agentUsage,
        );
        const agentData = agentChat
          ? transformAgentInfo(agentChat)
          : deepCopy(DEFAULT_SETTINGS);
        const newForm = assign(deepCopy(DEFAULT_SETTINGS), agentData, {
          settings: {
            out_of_range_reply: {
              enable: false,
            },
          },
        });
        setForm(newForm);

        if (agentChat) {
          setAgent(agentData);
          onAgentChange?.(agentData);
          loadModelList(agentData.agent_id, newForm);
          loadQuickCommandList();
          loadSlideCommandList();
          if (isResearchAgent) {
            const boundSkills = await skillApi.getAgentBuiltinSkills(agentData.agent_id);
            const locked = boundSkills.find(
              (s: any) => (s.skill_name || s.display_name) === RESEARCH_REQUIRED_SKILL_NAME,
            ) || null;
            setLockedSkill(locked);
            setSkills(boundSkills.filter((s: any) => s !== locked));
            setInitialSkills(boundSkills.filter((s: any) => s !== locked));
          }
        } else {
          await handleSave(true, newForm);
        }
      } finally {
        setIsLoading(false);
      }
    };

    useEffect(() => {
      loadData();
      loadBochaSetting();
    }, []);

    return (
      <Spin
        spinning={isLoading}
        classNames={{
          root: "h-full",
          container: "h-full overflow-y-auto",
        }}
      >
        <div className="flex-1 flex flex-col bg-white mt-3 box-border">
          <div className="max-w-3xl">
            {/* Model Setting */}
            <div className="flex mb-4">
              <div className="flex-none w-[100px] h-8 flex items-center justify-between gap-2">
                <div className="text-sm text-primary">
                  {t("module.model_setting")}
                </div>
              </div>
              <div className="mb-2">
                {!isResearchAgent && (
                  <div className="flex items-center gap-2">
                    <Checkbox
                      checked={form.settings?.fast_reasoning_config?.enable}
                      disabled
                    />
                    <div className="text-sm text-primary">
                      {t("model.fast_reasoning")}
                    </div>
                    <span className="text-xs text-placeholder">
                      {t("model.fast_reasoning_desc")}
                    </span>
                  </div>
                )}
                <ModelSelectPopover
                  value={getFastReasoningValue()}
                  channelId={form.settings?.fast_reasoning_config?.channel_id}
                  modelName={form.settings?.fast_reasoning_config?.model_name}
                  temperature={
                    form.settings?.fast_reasoning_config?.temperature
                  }
                  type={MODEL_USE_TYPE.REASONING}
                  onChange={setFastReasoningValue}
                  onTemperatureChange={(val) =>
                    setForm((prev: any) => ({
                      ...prev,
                      settings: {
                        ...prev.settings,
                        fast_reasoning_config: {
                          ...prev.settings.fast_reasoning_config,
                          temperature: val,
                        },
                      },
                    }))
                  }
                />

                {!isResearchAgent && (
                  <>
                    <div className="flex items-center gap-2 mt-2">
                      <Checkbox
                        checked={form.settings?.deep_thinking_config?.enable}
                        onChange={(e) =>
                          setForm((prev: any) => ({
                            ...prev,
                            settings: {
                              ...prev.settings,
                              deep_thinking_config: {
                                ...prev.settings.deep_thinking_config,
                                enable: e.target.checked,
                              },
                            },
                          }))
                        }
                      />
                      <div className="text-sm text-primary">
                        {t("model.deep_thinking")}
                      </div>
                      <span className="text-xs text-placeholder">
                        {t("model.deep_thinking_desc")}
                      </span>
                    </div>
                    {form.settings?.deep_thinking_config?.enable && (
                      <ModelSelectPopover
                        value={getDeepThinkingValue()}
                        channelId={form.settings?.deep_thinking_config?.channel_id}
                        modelName={form.settings?.deep_thinking_config?.model_name}
                        temperature={
                          form.settings?.deep_thinking_config?.temperature
                        }
                        type={MODEL_USE_TYPE.REASONING}
                        onChange={setDeepThinkingValue}
                        onTemperatureChange={(val) =>
                          setForm((prev: any) => ({
                            ...prev,
                            settings: {
                              ...prev.settings,
                              deep_thinking_config: {
                                ...prev.settings.deep_thinking_config,
                                temperature: val,
                              },
                            },
                          }))
                        }
                      />
                    )}
                  </>
                )}
              </div>
            </div>

            {/* Web Search */}
            <div className="flex mb-4">
              <div className="flex-none w-[100px] h-8 flex items-center justify-between gap-2">
                <div className="text-sm text-primary">
                  {t("module.web_search")}
                </div>
              </div>
              <div className="flex-1">
                <div className="flex items-center gap-2">
                  <Switch
                    checked={form.settings?.web_search_setting?.enable}
                    onChange={(checked) =>
                      setForm((prev: any) => ({
                        ...prev,
                        settings: {
                          ...prev.settings,
                          web_search_setting: {
                            ...prev.settings.web_search_setting,
                            enable: checked,
                          },
                        },
                      }))
                    }
                  />
                  <span className="text-sm text-secondary">
                    {t("module.web_search_desc")}
                  </span>
                </div>
                {form.settings?.web_search_setting?.enable && (
                  <div className="border rounded p-5 space-y-4 mt-3">
                    <div className="flex items-center gap-2">
                      <div className="flex-none w-[106px] text-sm text-primary">
                        {t("module.online_search_source")}
                      </div>
                      <SelectPlus
                        className="flex-1"
                        value={getSearchValue()}
                        useI18n={false}
                        options={[
                          ...(configuredModelsSupportWebSearch
                            ? [{ label: "模型", value: "model", icon: fastModelOption?.icon || "" }]
                            : []),
                          ...searchOptions,
                        ]}
                        onChange={setSearchValue}
                      />
                    </div>
                    <div className="flex items-center gap-2">
                      <div className="flex-none w-[106px] text-sm text-primary">
                        {t("module.online_search_recall_count")}
                      </div>
                      <div className="flex-1 flex items-center">
                        <Slider
                          className="flex-1"
                          min={1}
                          max={20}
                          step={1}
                          value={form.settings?.web_search_setting?.top_k || 20}
                          onChange={(val) =>
                            setForm((prev: any) => ({
                              ...prev,
                              settings: {
                                ...prev.settings,
                                web_search_setting: {
                                  ...prev.settings.web_search_setting,
                                  top_k: val,
                                },
                              },
                            }))
                          }
                        />
                        <span className="flex-none w-9 text-right text-dark text-sm">
                          {form.settings?.web_search_setting?.top_k || 20}
                        </span>
                      </div>
                    </div>
                  </div>
                )}
              </div>
            </div>

            {/* Question Rewrite */}
            {!isResearchAgent && (
            <div className="flex mb-4">
              <div className="flex-none w-[100px] h-8 flex items-center justify-between gap-2">
                <div className="text-sm text-primary">
                  {t("module.question_rewrite")}
                </div>
              </div>
              <div className="flex items-center gap-2">
                <Switch
                  checked={form.settings?.question_rewrite_config?.enable}
                  onChange={(checked) =>
                    setForm((prev: any) => ({
                      ...prev,
                      settings: {
                        ...prev.settings,
                        question_rewrite_config: {
                          ...prev.settings.question_rewrite_config,
                          enable: checked,
                        },
                      },
                    }))
                  }
                />
                <span className="text-sm text-secondary">
                  {t("module.question_rewrite_desc")}
                </span>
              </div>
            </div>
            )}

            {/* Generate Summary（研究智能体不需要） */}
            {!isResearchAgent && (
            <div className="flex mb-4">
              <div className="flex-none w-[100px] h-8 flex items-center justify-between gap-2">
                <div className="text-sm text-primary">
                  {t("module.generate_summary")}
                </div>
              </div>
              <div className="flex items-center gap-2">
                <Switch
                  checked={form.settings?.generate_summary?.enable}
                  onChange={(checked) =>
                    setForm((prev: any) => ({
                      ...prev,
                      settings: {
                        ...prev.settings,
                        generate_summary: {
                          ...prev.settings.generate_summary,
                          enable: checked,
                        },
                      },
                    }))
                  }
                />
                <span className="text-sm text-secondary">
                  {t("module.generate_summary_desc")}
                </span>
              </div>
            </div>
            )}

            {/* 定时研究智能体挂载的内置技能（与 workbench 技能配置同款） */}
            {isResearchAgent && (
            <div className="mb-4">
              <div className="flex items-center justify-between mb-3">
                <div className="text-sm font-medium text-primary">
                  {t("module.research_skills")}
                </div>
                <SkillPicker
                  value={skills}
                  translate={t}
                  disabled={skills.length >= MAX_SKILLS_COUNT}
                  onChange={(next) => setSkills(next)}
                />
              </div>
              <div className="flex flex-col gap-2">
                {/* 研究任务强制技能：常驻只读，不可删除 */}
                <div className="rounded-lg px-2 py-3 flex items-center justify-between bg-white">
                  <div className="flex-1 min-w-0 flex items-center gap-2">
                    {lockedSkill?.logo ? (
                      <SafeImage
                        className="size-8 rounded-full overflow-hidden shrink-0"
                        src={lockedSkill.logo}
                        alt=""
                        fallback="/images/default_agent.png"
                      />
                    ) : (
                      <div className="size-8 bg-[#F0F2F5] rounded flex items-center justify-center shrink-0">
                        <SvgIcon name="lightning" size="18" color="#2563EB" />
                      </div>
                    )}
                    <div className="flex-1 flex flex-col gap-0.5 overflow-hidden">
                      <div className="text-sm text-primary truncate">
                        {lockedSkill?.display_name || RESEARCH_REQUIRED_SKILL_NAME}
                      </div>
                      <div className="text-xs text-secondary truncate">
                        {t("module.research_skill_locked")}
                      </div>
                    </div>
                  </div>
                </div>
                {skills.map((skill: any) => {
                  const skillLibraryId = skill.skill_library_id || skill.id;
                  return (
                    <div
                      key={skillLibraryId}
                      className="rounded-lg px-2 py-3 flex items-center justify-between bg-white group"
                    >
                      <div className="flex-1 min-w-0 flex items-center gap-2">
                        {skill.logo ? (
                          <SafeImage
                            className="size-8 rounded-full overflow-hidden shrink-0"
                            src={skill.logo}
                            alt=""
                            fallback="/images/default_agent.png"
                          />
                        ) : null}
                        <div className={`size-8 bg-[#F0F2F5] rounded flex items-center justify-center shrink-0 ${skill.logo ? "hidden" : ""}`}>
                          <SvgIcon name="lightning" size="18" color="#2563EB" />
                        </div>
                        <div className="flex-1 flex flex-col gap-0.5 overflow-hidden">
                          <div className="text-sm text-primary truncate">
                            {skill.display_name || skill.skill_name}
                          </div>
                          {skill.description && (
                            <div className="text-xs text-secondary truncate">
                              {skill.description}
                            </div>
                          )}
                        </div>
                      </div>
                      <Button
                        color="danger"
                        variant="link"
                        className="invisible group-hover:visible"
                        icon={<DeleteOutlined />}
                        type="link"
                        data-testid="skill-remove"
                        onClick={() => handleSkillRemove(skillLibraryId)}
                      />
                    </div>
                  );
                })}
                {skills.length === 0 && (
                  <div className="text-sm text-placeholder text-center py-2">
                    {t("no_data")}
                  </div>
                )}
              </div>
            </div>
            )}

            {/* Suggested Questions */}
            {!isResearchAgent && (
            <div className="flex mb-4">
              <div className="flex-none w-[100px] h-8 flex items-center justify-between gap-2">
                <div className="text-sm text-primary">
                  {t("module.generate_suggested_questions")}
                </div>
              </div>
              <div className="flex items-center gap-2">
                <Switch
                  checked={form.settings?.generate_suggested_questions?.enable}
                  onChange={(checked) =>
                    setForm((prev: any) => ({
                      ...prev,
                      settings: {
                        ...prev.settings,
                        generate_suggested_questions: {
                          ...prev.settings.generate_suggested_questions,
                          enable: checked,
                        },
                      },
                    }))
                  }
                />
                <span className="text-sm text-secondary">
                  {t("module.generate_suggested_questions_desc")}
                </span>
              </div>
            </div>
            )}

            {/* Quick Command */}
            {!isResearchAgent && (
            <div className="flex mb-4">
              <div className="flex-none w-[100px] h-8 flex items-center justify-between gap-2">
                <div className="text-sm text-primary">
                  {t("module.quick_command")}
                </div>
              </div>
              <div className="flex-1 flex gap-2.5 items-center flex-wrap">
                {quickCommandList.map((item) => (
                  <div
                    key={item.prompt_id}
                    className="h-8 px-3 border rounded flex items-center text-sm text-primary"
                  >
                    {item.name}
                  </div>
                ))}
                <Button type="link" onClick={handleQuickCommandManage}>
                  {t("action_manage")}
                </Button>
              </div>
            </div>
            )}

            {/* Slide Command */}
            {!isResearchAgent && (
            <div className="flex mb-4">
              <div className="flex-none w-[100px] h-8 flex items-center justify-between gap-2">
                <div className="text-sm text-primary">
                  {t("module.slide_command")}
                </div>
              </div>
              <div className="flex-1 flex gap-2.5 items-center flex-wrap">
                {slideCommandList.map((item) => (
                  <div
                    key={item.prompt_id}
                    className="h-8 px-3 border rounded flex items-center text-sm text-primary"
                  >
                    {item.name}
                  </div>
                ))}
                <Button type="link" onClick={handleSlideCommandManage}>
                  {t("action_manage")}
                </Button>
              </div>
            </div>
            )}
          </div>

          <div className="mt-6">
            <Button
              type="primary"
              onClick={() => handleSave(false)}
              loading={isLoading}
            >
              {t("action_save")}
            </Button>
          </div>

          <QuickerDialog
            ref={quickerDialogRef}
            onChange={() => {
              loadQuickCommandList();
            }}
          />
          <SlideDialog
            ref={slideDialogRef}
            onChange={() => {
              loadSlideCommandList();
            }}
          />
        </div>
      </Spin>
    );
  },
);

export default ChatSetting;
