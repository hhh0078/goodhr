/** 本文件负责 系统配置编辑 的 Ant Design 页面。 */
"use client";
import { Alert, Button, Flex, Menu, Select, Tabs, Tag, Typography } from "antd";
import { SaveOutlined, UndoOutlined } from "@ant-design/icons";
import styles from "./page.module.css";
import { useEffect, useMemo, useState } from "react";
import GreetingLimitField from "@/components/admin/GreetingLimitField";
import { validateGreetingLimit } from "@/lib/greeting-quota";
import JsonEditor from "@/components/admin/JsonEditor";
import AIRechargePromotionForm from "@/components/admin/AIRechargePromotionForm";
import DefaultPromptsForm, { validateDefaultPromptsForm } from "@/components/admin/DefaultPromptsForm";
import AutoReplyLibraryForm, { AUTO_REPLY_LIBRARY_KEY, validateAutoReplyLibrary } from "@/components/admin/AutoReplyLibraryForm";
import { AI_RECHARGE_CONFIG_KEY, validateAIRechargePromotions } from "@/lib/ai-recharge";
import OnboardingRewardField, {
  validateOnboardingReward,
} from "@/components/admin/OnboardingRewardField";
import WechatOfficialConfigForm, {
  officialConfigForSave,
  parseOfficialConfig,
  validateOfficialConfig,
} from "@/components/admin/WechatOfficialConfigForm";
import {
  EmptyState,
  PageHeader,
  SectionPanel,
} from "@/components/admin/AdminUI";
import { useAdmin } from "@/components/admin/AdminApp";
import { cloudRequest } from "@/lib/admin-api";
import AIFallbackForm, { AI_FALLBACK_FORM_ID, type AIFallbackEditorState } from "@/components/admin/AIFallbackForm";
const categories = [
  "全部",
  "AI 配置",
  "基础配置",
  "订阅支付",
  "本地组件",
  "邀请帮助",
  "其他配置",
] as const;
/** SystemConfigPage 管理系统配置并按用途分类。 */
export default function SystemConfigPage() {
  const { user, notify, confirm, refreshWechatOfficialStatus } = useAdmin();
  const [configs, setConfigs] = useState<any[]>([]);
  const [category, setCategory] = useState<(typeof categories)[number]>("全部");
  const [activeKey, setActiveKey] = useState("");
  const [draft, setDraft] = useState("{}");
  const [original, setOriginal] = useState("{}");
  const [loading, setLoading] = useState(false);
  const [appSection, setAppSection] = useState("public");
  const [fallbackEditor, setFallbackEditor] = useState<AIFallbackEditorState>({ dirty: false, loading: true, saving: false, ready: false });
  const [fallbackReset, setFallbackReset] = useState(0);
  const [defaultPrompts, setDefaultPrompts] = useState<Record<string, string>>({});
  /** load 读取全部系统配置并保持当前选中项。 */
  async function load() {
    setLoading(true);
    try {
      const [data, promptData] = await Promise.all([
        cloudRequest("/api/admin/system/configs/"),
        // 默认值读取失败不阻断已有系统配置，专用字段仍可直接编辑和保存。
        cloudRequest("/api/system/default-prompts").catch(() => ({ prompts: {} })),
      ]);
      setDefaultPrompts(promptData.prompts || {});
      const nextConfigs = [...(Array.isArray(data.configs) ? data.configs : [])];
      const appConfig = nextConfigs.find((item: any) => configKey(item) === "system.app_config");
      if (appConfig) nextConfigs.push({
        ...appConfig,
        config_key: AI_RECHARGE_CONFIG_KEY,
        description: "按充值门槛赠送 AI 余额，支持多个活动；赠送余额最后使用且不可退款。",
      });
      setConfigs(nextConfigs);
      const requestedKey = activeKey || new URLSearchParams(window.location.search).get("key");
      const selected =
        nextConfigs.find((item: any) => configKey(item) === requestedKey) ||
        nextConfigs[0];
      if (selected) selectDirect(selected);
    } catch (error) {
      notify(
        error instanceof Error ? error.message : "系统配置读取失败",
        "error",
      );
    } finally {
      setLoading(false);
    }
  }
  useEffect(() => {
    if (new URLSearchParams(window.location.search).get("section") === "ai-fallback") setAppSection("ai-fallback");
  }, []);
  useEffect(() => {
    if (user?.role === "super_admin") void load();
  }, [user]);
  const filtered = useMemo(
    () =>
      configs.filter(
        (item) =>
          category === "全部" || configCategory(configKey(item)) === category,
      ),
    [configs, category],
  );
  const active = configs.find((item) => configKey(item) === activeKey) || null;
  const editingFallback = activeKey === "system.app_config" && appSection === "ai-fallback";
  const dirty = editingFallback ? fallbackEditor.dirty : draft !== original;
  const busy = loading || (editingFallback && fallbackEditor.saving);
  const isWechatConfig = activeKey === "system.wechat_official_account";
  const isOnboardingConfig = activeKey === "system.onboarding_config";
  const isRechargeConfig = activeKey === AI_RECHARGE_CONFIG_KEY;
  const jsonError =
    validateJSON(draft) ||
    (activeKey === "system.app_config" ? validateGreetingLimit(draft) : "") ||
    (isWechatConfig ? validateOfficialConfig(draft) : "") ||
    (isOnboardingConfig ? validateOnboardingReward(draft) : "") ||
    (activeKey === "ai.default_prompts" ? validateDefaultPromptsForm(draft) : "") ||
    (activeKey === AUTO_REPLY_LIBRARY_KEY ? validateAutoReplyLibrary(draft) : "") ||
    (isRechargeConfig || activeKey === "system.app_config" ? validateAIRechargePromotions(draft) : "");
  /** selectDirect 不经确认直接切换当前配置。 */
  function selectDirect(item: any) {
    const value = prettyJSON(item.config_value ?? item.value);
    setActiveKey(configKey(item));
    setDraft(value);
    setOriginal(value);
  }
  /** selectConfig 在存在未保存修改时确认是否放弃。 */
  async function selectConfig(item: any) {
    if (configKey(item) === activeKey || busy) return;
    if (
      dirty &&
      !(await confirm(
        "放弃未保存修改",
        "当前配置有未保存修改，确认切换到其他配置吗？",
      ))
    )
      return;
    setFallbackEditor({ dirty: false, loading: true, saving: false, ready: false });
    selectDirect(item);
  }
  /** chooseAppSection 切换公共配置分区前沿用未保存确认，避免保留旧JSON草稿覆盖刚保存的备用字段。 */
  async function chooseAppSection(section: string) {
    if (section === appSection || busy) return;
    if (dirty && !(await confirm("放弃未保存修改", "当前配置有未保存修改，确认切换到其他配置吗？"))) return;
    setDraft(original);
    setFallbackEditor({ dirty: false, loading: true, saving: false, ready: false });
    setAppSection(section);
  }
  /** chooseKey 让桌面菜单和手机选择框共用同一套切换与草稿确认逻辑。 */
  function chooseKey(key: string) {
    const item = filtered.find(entry => configKey(entry) === key);
    if (item) void selectConfig(item);
  }
  /** save 校验并保存当前系统配置。 */
  async function save() {
    if (!active || jsonError)
      return notify(jsonError || "请选择系统配置", "warning");
    setLoading(true);
    try {
      const formatted = isWechatConfig
        ? officialConfigForSave(draft)
        : prettyJSON(draft);
      const originalValue = active.config_value ?? active.value;
      const expected = typeof originalValue === "string" ? originalValue : JSON.stringify(originalValue ?? {});
      const protectVersion = ["ai.default_prompts", AUTO_REPLY_LIBRARY_KEY, "system.app_config", AI_RECHARGE_CONFIG_KEY].includes(activeKey);
      await cloudRequest(
        `/api/admin/system/configs/${encodeURIComponent(isRechargeConfig ? "system.app_config" : activeKey)}`,
        { method: "PUT", body: { config_value: formatted, ...(protectVersion ? { expected_config_value: expected } : {}) } },
      );
      setDraft(formatted);
      setOriginal(formatted);
      notify(`${configTitle(activeKey)}已保存`, "success");
      await load();
      if (isWechatConfig || isOnboardingConfig)
        await refreshWechatOfficialStatus();
    } catch (error) {
      notify(error instanceof Error ? error.message : "保存失败", "error");
    } finally {
      setLoading(false);
    }
  }
  /** resetDraft 恢复当前配置的服务端内容。 */
  function resetDraft() {
    if (editingFallback) { setFallbackReset(value => value + 1); return; }
    setDraft(original);
  }
  if (user?.role !== "super_admin")
    return (
      <SectionPanel>
        <EmptyState text="只有超级管理员可以访问此页面" />
      </SectionPanel>
    );
  return (
    <>
      <PageHeader
        title="系统配置"
        description="按用途查看和修改，保存后生效。"
        actions={
          <>

            <Button
              icon={<UndoOutlined aria-hidden="true" />}
              disabled={!dirty || busy}
              onClick={resetDraft}
            >
              撤销修改
            </Button>
            <Button
              type={"primary"}
              aria-label="保存当前配置"
              icon={<SaveOutlined aria-hidden="true" />}
              htmlType={editingFallback ? "submit" : "button"}
              form={editingFallback ? AI_FALLBACK_FORM_ID : undefined}
              loading={editingFallback ? fallbackEditor.saving : loading}
              disabled={!active || !dirty || busy || (editingFallback ? !fallbackEditor.ready : Boolean(jsonError))}
              onClick={editingFallback ? undefined : () => void save()}
            >
              保存当前配置
            </Button>
          </>
        }
      />
      <Tabs
        activeKey={category}
        onChange={(value) => setCategory(value as (typeof categories)[number])}
        items={categories.map((item) => ({ key: item, label: item }))}
      />
      {configs.length ? (
        <div className={styles.layout14} style={{ display: "grid", gap: 16 }}>
          <Select
            className={styles.compactConfigPicker}
            aria-label="选择配置"
            showSearch={{ optionFilterProp: "label" }}
            placeholder={filtered.length ? "选择配置项" : "这个分类还没有配置"}
            disabled={!filtered.length}
            value={filtered.some(item => configKey(item) === activeKey) ? activeKey : undefined}
            onChange={chooseKey}
            options={filtered.map(item => ({ value: configKey(item), label: configTitle(configKey(item)) }))}
          />
          <Menu
            className={styles.configMenu}
            mode="inline"
            selectedKeys={[activeKey]}
            style={{ borderInlineEnd: 0 }}
            onClick={({ key }) => chooseKey(key)}
            items={filtered.map((item) => ({
              key: configKey(item),
              style: { height: "auto", lineHeight: "normal" },
              label: (
                <Flex vertical gap={4} style={{ padding: "8px 0" }}>
                  <Typography.Text strong>
                    {configTitle(configKey(item))}
                  </Typography.Text>
                  <Typography.Text
                    type="secondary"
                    style={{
                      fontSize: 12,
                      whiteSpace: "normal",
                      lineHeight: 1.5,
                    }}
                  >
                    {item.description || configKey(item)}
                  </Typography.Text>
                </Flex>
              ),
            }))}
          />
          <SectionPanel>
            {active ? (
              <>
                <Flex
                  className={
                    styles.layout8 + " " + styles.layout9 + " " + styles.layout8
                  }
                  gap={1.5 * 8}
                  style={{ marginBottom: 16, justifyContent: "space-between" }}
                >
                  <div>
                    <Typography.Title
                      level={2}
                      style={{
                        display: "block",
                        margin: 0,
                        fontSize: 20,
                        fontWeight: 780,
                      }}
                    >
                      {configTitle(activeKey)}
                    </Typography.Title>
                    <Typography.Text
                      style={{
                        display: "block",
                        margin: 0,
                        marginTop: 4,
                        color: "var(--goodhr-text-secondary)",
                        fontSize: 13,
                      }}
                    >
                      {active.description || activeKey}
                    </Typography.Text>
                    <Typography.Text
                      style={{
                        display: "block",
                        margin: 0,
                        marginTop: 4,
                        color: "var(--goodhr-text-secondary)",
                        fontFamily: "monospace",
                        fontSize: 11,
                      }}
                    >
                      {activeKey}
                    </Typography.Text>
                  </div>
                  <Flex gap={1 * 8}>
                    <Tag
                      color={
                        (
                          isWechatConfig
                            ? parseOfficialConfig(draft).enabled !== true
                            : active.enabled === false
                        )
                          ? undefined
                          : "success"
                      }
                    >
                      {(
                        isWechatConfig
                          ? parseOfficialConfig(draft).enabled !== true
                          : active.enabled === false
                      )
                        ? "已停用"
                        : "已启用"}
                    </Tag>
                    {dirty ? (
                      <Tag color={"warning"}>{"有未保存修改"}</Tag>
                    ) : null}
                  </Flex>
                </Flex>
                {activeKey === "ai.default_prompts" ? (
                  <Alert
                    type={"info"}
                    showIcon={true}
                    title={
                      <>
                        筛选、简历识别和自动回复的提示词按用途编辑。自动回复在下一轮读取最新设置。
                      </>
                    }
                    style={{ marginBottom: 16 }}
                  />
                ) : null}
                {activeKey === "system.guide" ? (
                  <Alert
                    type={"info"}
                    showIcon={true}
                    title={
                      <>
                        videos 数组可配置多条视频，按数组顺序展示。title 填标题，src
                        填 HTTPS 的 .m3u8 或 .mp4 视频直链，enabled 控制是否显示。
                        修改时请保留其他指南字段。
                      </>
                    }
                    style={{ marginBottom: 16 }}
                  />
                ) : null}
                {activeKey === "system.ai_time_plans" ? <Alert type="info" showIcon style={{ marginBottom: 12 }} title="价格 price_cents、额度 balance_cents 均填分；天数 duration_days。省略 balance_cents 时默认 999900 分（9,999 元），续费补足、到期清零。修改价格或额度只影响新订单。" /> : null}
                {activeKey === "system.subscription_plans" ? (
                  <Alert
                    type={"info"}
                    showIcon={true}
                    title={
                      <>
                        每个套餐都要保留 member_type 和 allow_auto_reply。Plus
                        基础版设为 false，Max 全能版设为
                        true；保存时后端也会再次校验。
                      </>
                    }
                    style={{ marginBottom: 16 }}
                  />
                ) : null}
                {activeKey === "system.payment_wechat" ? (
                  <Alert
                    type={"info"}
                    showIcon={true}
                    title={
                      <>
                        商户私钥和微信支付公钥请填写容器内文件路径，例如
                        /run/secrets/wechat/apiclient_key.pem。替换文件后会自动重新加载，不用复制
                        Base64。
                      </>
                    }
                    style={{ marginBottom: 16 }}
                  />
                ) : null}
                {activeKey === "system.app_config" ? <Tabs activeKey={appSection} onChange={value => void chooseAppSection(value)} items={[{ key: "public", label: "公共配置" }, { key: "ai-fallback", label: "备用AI" }]} /> : null}
                {!editingFallback && jsonError ? (
                  <Alert
                    type={"error"}
                    showIcon={true}
                    title={<>{jsonError}</>}
                    style={{ marginBottom: 16 }}
                  />
                ) : null}
                {editingFallback ? (
                  <AIFallbackForm onStateChange={setFallbackEditor} onSaved={load} resetVersion={fallbackReset} />
                ) : activeKey === "ai.default_prompts" ? (
                  <DefaultPromptsForm value={draft} defaults={defaultPrompts} onChange={setDraft} disabled={loading} />
                ) : activeKey === AUTO_REPLY_LIBRARY_KEY ? (
                  <AutoReplyLibraryForm value={draft} onChange={setDraft} disabled={loading} />
                ) : isWechatConfig ? (
                  <WechatOfficialConfigForm
                    value={draft}
                    onChange={setDraft}
                    notify={notify}
                  />
                ) : isRechargeConfig ? (
                  <AIRechargePromotionForm value={draft} onChange={setDraft} disabled={loading} />
                ) : (
                  <>
                    {activeKey === "system.app_config" ? <GreetingLimitField value={draft} onChange={setDraft} disabled={busy} /> : null}
                    {isOnboardingConfig ? (
                      <OnboardingRewardField
                        value={draft}
                        onChange={setDraft}
                      />
                    ) : null}
                    <JsonEditor value={draft} onChange={setDraft} />
                  </>
                )}
              </>
            ) : (
              <EmptyState text="请选择一项配置" />
            )}
          </SectionPanel>
        </div>
      ) : (
        <SectionPanel>
          <EmptyState text="暂无系统配置" />
        </SectionPanel>
      )}
    </>
  );
}
/** configKey 返回配置记录的统一键名。 */
function configKey(item: any) {
  return String(item?.config_key || item?.key || "");
}
/** configCategory 根据配置键返回业务分类。 */
function configCategory(key: string): (typeof categories)[number] {
  if (key === "system.ai_time_plans") return "订阅支付";
  if (key === AI_RECHARGE_CONFIG_KEY) return "其他配置";
  if (key === AUTO_REPLY_LIBRARY_KEY) return "AI 配置";
  if (key === "system.wechat_official_account") return "其他配置";
  if (key.startsWith("ai.") || key.includes("prompt")) return "AI 配置";
  if (key.includes("subscription") || key.includes("payment"))
    return "订阅支付";
  if (
    key.includes("onboarding") ||
    key.includes("runtime") ||
    key.includes("browser_extension") ||
    key.includes("agent")
  )
    return "本地组件";
  if (key.includes("invite") || key.includes("guide") || key.includes("help"))
    return "邀请帮助";
  return "基础配置";
}
/** configTitle 返回系统配置的中文标题。 */
function configTitle(key: string) {
  return (
    (
      {
        "ai.default_prompts": "AI 默认提示词",
        [AUTO_REPLY_LIBRARY_KEY]: "自动回复话术",
        "system.app_config": "公共系统配置",
        [AI_RECHARGE_CONFIG_KEY]: "充值活动配置",
        "system.ai_time_plans": "AI 时间套餐",
        "system.subscription_plans": "历史会员套餐",
        "system.onboarding_config": "本地程序与组件",
        "system.browser_extension": "浏览器插件下载",
        "system.invite_config": "邀请奖励",
        "system.email_recovery": "自动挽回邮件",
        "system.guide": "帮助中心",
        "system.payment_wechat": "微信支付配置",
        "system.wechat_official_account": "公众号配置",
      } as Record<string, string>
    )[key] || key
  );
}
/** prettyJSON 将任意配置值格式化为缩进 JSON。 */
function prettyJSON(value: unknown) {
  try {
    const parsed = typeof value === "string" ? JSON.parse(value) : value;
    return JSON.stringify(parsed ?? {}, null, 2);
  } catch {
    return String(value || "");
  }
}
/** validateJSON 校验 JSON 文本并返回中文错误。 */
function validateJSON(value: string) {
  try {
    JSON.parse(value || "{}");
    return "";
  } catch (error) {
    return `JSON 语法错误：${error instanceof Error ? error.message : "格式不正确"}`;
  }
}
