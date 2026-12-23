import React, { useEffect, useState } from "react";
import {
  Form,
  Radio,
  Switch,
  InputNumber,
  Button,
  Tag,
  Divider,
  message,
  Modal,
  Space,
  Spin,
} from "antd";
import {
  CheckOutlined,
  CheckCircleFilled,
  ExclamationCircleOutlined,
} from "@ant-design/icons";
import { t } from "@/locales";
import { settingApi } from "@/api/modules/setting";
type PasswordStrengthLevel = "strong" | "medium" | "weak";
type ExpirePeriod = "30" | "60" | "90" | "180" | "custom";

interface PasswordSecurityConfig {
  strength: PasswordStrengthLevel;
  expire_enabled: boolean;
  expire_period: ExpirePeriod;
  custom_expire_days: number;
  force_change_on_expired: boolean;
  brute_force_enabled: boolean;
  lock_after_failures: number;
  lock_duration_minutes: number;
  first_login_change_required: boolean;
}
// 未配置时的回退配置（弱密码，所有额外防护开关关闭，兼容老企业历史行为）
const UNCONFIGURED_CONFIG: PasswordSecurityConfig = {
  strength: "weak",
  expire_enabled: false,
  expire_period: "90",
  custom_expire_days: 90,
  force_change_on_expired: false,
  brute_force_enabled: false,
  lock_after_failures: 3,
  lock_duration_minutes: 15,
  first_login_change_required: false,
};

// 恢复默认配置（等保三级推荐标准：强密码，安全策略全开）
const RECOMMENDED_DEFAULT_CONFIG: PasswordSecurityConfig = {
  strength: "strong",
  expire_enabled: true,
  expire_period: "90",
  custom_expire_days: 90,
  force_change_on_expired: true,
  brute_force_enabled: true,
  lock_after_failures: 3,
  lock_duration_minutes: 15,
  first_login_change_required: true,
};

const SETTING_KEY = "password_security_policy";


// 请求去重：防止 React StrictMode 开发模式或快速切换导致重复调用 API
let inFlightSettingPromise: Promise<any> | null = null;
const fetchSettingPolicy = () => {
  if (inFlightSettingPromise) {
    return inFlightSettingPromise;
  }
  inFlightSettingPromise = settingApi.get(SETTING_KEY).finally(() => {
    inFlightSettingPromise = null;
  });
  return inFlightSettingPromise;
};
export function PasswordStrengthPage() {
  const [config, setConfig] = useState<PasswordSecurityConfig>({
    ...UNCONFIGURED_CONFIG,
  });
  const [settingId, setSettingId] = useState<number | null>(null);
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  // 密码强度文案映射
  const STRENGTH_DESC_MAP: Record<PasswordStrengthLevel, string> = {
    strong: t("passwordStrength.desc_strong"),
    medium: t("passwordStrength.desc_medium"),
    weak: t("passwordStrength.desc_weak"),
  };

  // 首次挂载获取已有配置，未配置时使用前端默认值兜底
  useEffect(() => {
    let active = true;
    const fetchSetting = async () => {
      setLoading(true);
      try {
        const res: any = await fetchSettingPolicy();
        if (active) {
          if (res && res.data && res.data.value) {
            setSettingId(res.data.setting_id);
            try {
              const parsed = JSON.parse(res.data.value);
              setConfig((prev) => ({ ...UNCONFIGURED_CONFIG, ...parsed }));
            } catch (e) {
              console.error("Failed to parse password_security_policy setting:", e);
            }
          } else {
            // 未设置过的企业：默认展示弱密码，安全策略均关闭
            setConfig({ ...UNCONFIGURED_CONFIG });
          }
        }
      } catch (err) {
        console.error("Failed to load password security policy:", err);
      } finally {
        if (active) {
          setLoading(false);
        }
      }
    };
    fetchSetting();
    return () => {
      active = false;
    };
  }, []);

  const handleSave = async () => {
    // 输入合法性防御
    if (
      config.expire_period === "custom" &&
      (!config.custom_expire_days || config.custom_expire_days < 1)
    ) {
      message.warning(t("passwordStrength.custom_period_required"));
      return;
    }
    if (config.brute_force_enabled) {
      if (!config.lock_after_failures || config.lock_after_failures < 1) {
        message.warning(t("passwordStrength.failures_required"));
        return;
      }
      if (!config.lock_duration_minutes || config.lock_duration_minutes < 1) {
        message.warning(t("passwordStrength.duration_required"));
        return;
      }
    }

    setSaving(true);
    try {
      const payload = {
        key: SETTING_KEY,
        value: JSON.stringify(config),
      };

      let sid = settingId;
      if (!sid) {
        try {
          const checkRes: any = await settingApi.get(SETTING_KEY);
          if (checkRes?.data?.setting_id) {
            sid = checkRes.data.setting_id;
            setSettingId(sid);
          }
        } catch (_e) {
          // ignore check error
        }
      }

      if (sid) {
        await settingApi.update(sid, payload);
      } else {
        const res: any = await settingApi.create(payload);
        if (res?.data?.setting_id) {
          setSettingId(res.data.setting_id);
        }
      }
      message.success(t("action.save_success"));
    } catch (err) {
      console.error("Failed to save password security policy:", err);
      message.error(t("passwordStrength.save_failed"));
    } finally {
      setSaving(false);
    }
  };

  const handleResetDefault = () => {
    Modal.confirm({
      title: t("passwordStrength.reset_title"),
      icon: <ExclamationCircleOutlined />,
      content: t("passwordStrength.reset_content"),
      okText: t("action.confirm"),
      cancelText: t("action.cancel"),
      onOk: () => {
        setConfig({ ...RECOMMENDED_DEFAULT_CONFIG });
        message.info(t("passwordStrength.reset_done"));
      },
    });
  };
  return (
    <div className="h-full flex flex-col bg-white px-2 box-border">
      <Spin spinning={loading}>
      <div className="flex-1 overflow-y-auto max-w-4xl py-2">
        <Form layout="vertical">
          {/* 一、密码强度 */}
          <section className="mb-8">
            <div className="flex items-center gap-2 mb-2">
              <h2 className="font-semibold text-base text-primary m-0">
                {t("module.password_strength")}
              </h2>
            </div>
            <div className="text-secondary text-xs mb-4">
              {t("passwordStrength.strength_desc")}
            </div>

            <div className="grid grid-cols-3 gap-4 max-w-2xl">
              {/* 强（推荐） */}
              <div
                onClick={() =>
                  setConfig((prev) => ({ ...prev, strength: "strong" }))
                }
                className={`relative border rounded-lg p-3.5 cursor-pointer transition-all flex items-center justify-between select-none ${
                  config.strength === "strong"
                    ? "border-[#3664EF] bg-[#F5F8FF] ring-1 ring-[#3664EF]"
                    : "border-gray-200 hover:border-gray-300 bg-white"
                }`}
              >
                <div className="flex items-center gap-2 flex-wrap">
                  <span className="font-medium text-sm text-primary">
                    {t("passwordStrength.strong_recommended")}
                  </span>
                  <Tag className="!border-none !bg-[#E3F6E0] !text-[#09BB07] !text-xs !px-1.5 !py-0 !m-0 inline-flex items-center gap-1 font-normal">
                    <CheckCircleFilled className="text-xs text-[#09BB07]" /> {t("passwordStrength.level3")}
                  </Tag>
                </div>
                {config.strength === "strong" && (
                  <CheckOutlined className="text-[#3664EF] font-bold" />
                )}
              </div>

              {/* 中 */}
              <div
                onClick={() =>
                  setConfig((prev) => ({ ...prev, strength: "medium" }))
                }
                className={`relative border rounded-lg p-3.5 cursor-pointer transition-all flex items-center justify-between select-none ${
                  config.strength === "medium"
                    ? "border-[#3664EF] bg-[#F5F8FF] ring-1 ring-[#3664EF]"
                    : "border-gray-200 hover:border-gray-300 bg-white"
                }`}
              >
                <span className="font-medium text-sm text-primary">{t("passwordStrength.medium")}</span>
                {config.strength === "medium" && (
                  <CheckOutlined className="text-[#3664EF] font-bold" />
                )}
              </div>

              {/* 弱 */}
              <div
                onClick={() =>
                  setConfig((prev) => ({ ...prev, strength: "weak" }))
                }
                className={`relative border rounded-lg p-3.5 cursor-pointer transition-all flex items-center justify-between select-none ${
                  config.strength === "weak"
                    ? "border-[#3664EF] bg-[#F5F8FF] ring-1 ring-[#3664EF]"
                    : "border-gray-200 hover:border-gray-300 bg-white"
                }`}
              >
                <span className="font-medium text-sm text-primary">{t("passwordStrength.weak")}</span>
                {config.strength === "weak" && (
                  <CheckOutlined className="text-[#3664EF] font-bold" />
                )}
              </div>
            </div>

            {/* 选中强度的说明文案 */}
            <div className="mt-3 p-3 bg-[#F8F9FB] rounded border border-gray-100 max-w-2xl">
              <div className="text-secondary text-xs leading-relaxed">
                {STRENGTH_DESC_MAP[config.strength]}
              </div>
            </div>
          </section>

          <Divider style={{ margin: "20px 0" }} />

          {/* 二、定期更换提醒 */}
          <section className="mb-8">
            <div className="flex items-center gap-2 mb-2">
              <h2 className="font-semibold text-base text-primary m-0">
                {t("passwordStrength.expire_title")}
              </h2>
            </div>
            <div className="text-secondary text-xs mb-4">
              {t("passwordStrength.expire_desc")}
            </div>

            <div className="p-4 border rounded-lg bg-[#FAFAFA] max-w-2xl">
              <div className="flex items-center justify-between mb-3">
                <span className="text-sm text-primary font-medium">
                  {t("passwordStrength.enable_expire")}
                </span>
                <Switch
                  checked={config.expire_enabled}
                  onChange={(checked) =>
                    setConfig((prev) => ({
                      ...prev,
                      expire_enabled: checked,
                    }))
                  }
                />
              </div>

              {config.expire_enabled ? (
                <div className="space-y-4 pt-1">
                  {/* 更换周期选项 */}
                  <div>
                    <div className="text-xs text-primary font-medium mb-2">
                      {t("passwordStrength.period_options")}
                    </div>
                    <Radio.Group
                      value={config.expire_period}
                      onChange={(e) =>
                        setConfig((prev) => ({
                          ...prev,
                          expire_period: e.target.value,
                        }))
                      }
                      className="flex items-center flex-wrap gap-4"
                    >
                      <Radio value="30">{t("passwordStrength.days", { days: "30" })}</Radio>
                      <Radio value="60">{t("passwordStrength.days", { days: "60" })}</Radio>
                      <Radio value="90">{t("passwordStrength.days", { days: "90" })}</Radio>
                      <Radio value="180">{t("passwordStrength.days", { days: "180" })}</Radio>
                      <Radio value="custom">
                        <span className="inline-flex items-center gap-1.5">
                          {t("passwordStrength.custom")}
                          <InputNumber
                            min={1}
                            max={365}
                            disabled={config.expire_period !== "custom"}
                            value={config.custom_expire_days}
                            onChange={(val) =>
                              setConfig((prev) => ({
                                ...prev,
                                custom_expire_days: val || 90,
                              }))
                            }
                            size="small"
                            className="w-20 mx-1"
                          />
                          {t("passwordStrength.day")}
                        </span>
                      </Radio>
                    </Radio.Group>
                    <div className="text-secondary text-xs mt-1.5">
                      {t("passwordStrength.expire_note")}
                    </div>
                  </div>

                  {/* 到期处置 */}
                  <div className="pt-2 border-t border-gray-200">
                    <div className="flex items-center gap-3">
                      <span className="text-xs text-primary font-medium">
                        {t("passwordStrength.force_change")}
                      </span>
                      <Switch
                        size="small"
                        checked={config.force_change_on_expired}
                        onChange={(checked) =>
                          setConfig((prev) => ({
                            ...prev,
                            force_change_on_expired: checked,
                          }))
                        }
                      />
                    </div>
                    <div className="text-secondary text-xs mt-1">
                      {t("passwordStrength.force_change_note")}
                    </div>
                  </div>
                </div>
              ) : (
                <div className="text-secondary text-xs">
                  {t("passwordStrength.expire_off_note")}
                </div>
              )}
            </div>
          </section>

          <Divider style={{ margin: "20px 0" }} />

          {/* 三、防暴力破解 */}
          <section className="mb-8">
            <div className="flex items-center gap-2 mb-2">
              <h2 className="font-semibold text-base text-primary m-0">
                {t("passwordStrength.brute_title")}
              </h2>
            </div>
            <div className="text-secondary text-xs mb-4">
              {t("passwordStrength.brute_desc")}
            </div>

            <div className="p-4 border rounded-lg bg-[#FAFAFA] max-w-2xl">
              <div className="flex items-center justify-between mb-3">
                <span className="text-sm text-primary font-medium">
                  {t("passwordStrength.enable_brute")}
                </span>
                <Switch
                  checked={config.brute_force_enabled}
                  onChange={(checked) =>
                    setConfig((prev) => ({
                      ...prev,
                      brute_force_enabled: checked,
                    }))
                  }
                />
              </div>

              <div
                className={`flex items-center flex-wrap gap-2 text-sm transition-opacity ${
                  config.brute_force_enabled
                    ? "text-primary opacity-100"
                    : "text-secondary opacity-50 pointer-events-none"
                }`}
              >
                <span>{t("passwordStrength.lock_prefix")}</span>
                <InputNumber
                  min={1}
                  max={20}
                  size="small"
                  className="w-16"
                  disabled={!config.brute_force_enabled}
                  value={config.lock_after_failures}
                  onChange={(val) =>
                    setConfig((prev) => ({
                      ...prev,
                      lock_after_failures: val || 3,
                    }))
                  }
                />
                <span>{t("passwordStrength.lock_middle")}</span>
                <InputNumber
                  min={1}
                  max={1440}
                  size="small"
                  className="w-20"
                  disabled={!config.brute_force_enabled}
                  value={config.lock_duration_minutes}
                  onChange={(val) =>
                    setConfig((prev) => ({
                      ...prev,
                      lock_duration_minutes: val || 15,
                    }))
                  }
                />
                <span>{t("passwordStrength.lock_suffix")}</span>
              </div>
            </div>
          </section>

          <Divider style={{ margin: "20px 0" }} />

          {/* 四、首次登录改密 */}
          <section className="mb-8">
            <div className="flex items-center gap-2 mb-2">
              <h2 className="font-semibold text-base text-primary m-0">
                {t("passwordStrength.first_login_title")}
              </h2>
            </div>

            <div className="p-4 border rounded-lg bg-[#FAFAFA] max-w-2xl">
              <div className="flex items-center justify-between mb-2">
                <span className="text-sm text-primary font-medium">
                  {t("passwordStrength.first_login_switch")}
                </span>
                <Switch
                  checked={config.first_login_change_required}
                  onChange={(checked) =>
                    setConfig((prev) => ({
                      ...prev,
                      first_login_change_required: checked,
                    }))
                  }
                />
              </div>
              <div className="text-secondary text-xs leading-relaxed">
                {t("passwordStrength.first_login_note")}
              </div>
            </div>
          </section>
        </Form>
      </div>
      </Spin>

      {/* 底部操作栏 */}
      <Divider style={{ margin: "12px 0" }} />
      <div className="py-2 flex items-center gap-3">
        <Button type="primary" loading={saving} onClick={handleSave}>
          {t("passwordStrength.save")}
        </Button>
        <Button onClick={handleResetDefault}>{t("passwordStrength.reset_title")}</Button>
      </div>
    </div>
  );
}

export default PasswordStrengthPage;
