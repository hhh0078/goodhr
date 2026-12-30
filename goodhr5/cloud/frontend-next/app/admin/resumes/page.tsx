/** 文件作用说明：提供紧凑候选人简历库，支持多条件查询、手动维护、本地 AI 导入、备注及人工推荐。 */
"use client";
import { Avatar, Button, Empty, Flex, Input, Pagination, Select, Space, Table, Tag, Typography } from "antd";
import { DownloadOutlined, FilterOutlined, PlusOutlined, SafetyCertificateOutlined, SearchOutlined, SettingOutlined } from "@ant-design/icons";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { useEffect, useRef, useState } from "react";
import { SectionPanel } from "@/components/admin/AdminUI";
import { useAdmin } from "@/components/admin/AdminApp";
import AdminDialog from "@/components/admin/AdminDialog";
import ExtensionPairApproval from "@/components/admin/ExtensionPairApproval";
import ResumeFolderManager from "@/components/admin/resumes/ResumeFolderManager";
import ResumeExportDialog from "@/components/admin/resumes/ResumeExportDialog";
import ResumeDeleteDialog from "@/components/admin/resumes/ResumeDeleteDialog";
import ResumeWorkspace from "@/components/admin/resumes/ResumeWorkspace";
import ResumeAddDialog from "@/components/admin/resumes/ResumeAddDialog";
import ResumeLibrarySettingsDialog from "@/components/admin/resumes/ResumeLibrarySettingsDialog";
import { cloudRequest } from "@/lib/admin-api";
import { BROWSER_EXTENSION_SUPPORTED_PLATFORM_TEXT } from "@/lib/browser-extension-platforms";
import { loadResumePositions, loadResumeFolders } from "@/lib/resume-api";
import { orderResumeFolders, parseResumeFolderOrder, rememberResumeFolder, resumeFolderPreferenceKey } from "@/lib/resume-folder-preferences";
import { experienceLabel, genderLabel, isReadOnlyResume, recordTime, resumeAge, resumeAvatarSource, salaryLabel, sourceLabel, sourceOptions, stageLabel, workYearsLabel, type PositionOption, type Resume, type ResumeFolder } from "@/lib/resume-types";
import styles from "./page.module.css";

const filterKeys = ["q", "phone", "position_id", "source_type", "region", "education_level", "work_years", "work_status", "tag", "folder_id", "creator", "created_from", "created_to"] as const;
type Filters = Record<(typeof filterKeys)[number], string>;
/** readFilters 恢复 URL 中的搜索条件，返回列表仍保留原查询。 */
function readFilters(params: URLSearchParams): Filters { return Object.fromEntries(filterKeys.map((key) => [key, params.get(key) || ""])) as Filters; }
/** ResumesPage 在列表中维护简历，所有人工操作与自动任务入库分开。 */
export default function ResumesPage() {
  const router = useRouter(); const params = useSearchParams(); const queryText = params.toString();
  const { notify, user } = useAdmin();
  const folderPreferenceKey = resumeFolderPreferenceKey(String(user?.id || user?.email || ""));
  const [filters, setFilters] = useState<Filters>(() => readFilters(new URLSearchParams(queryText)));
  const [moreFilters, setMoreFilters] = useState(filterKeys.slice(4).some((key) => Boolean(params.get(key))));
  const [items, setItems] = useState<Resume[]>([]);
  const [positions, setPositions] = useState<PositionOption[]>([]);
  const [loading, setLoading] = useState(false);
  const [total, setTotal] = useState(0);
  const [realTotal, setRealTotal] = useState(0); const [builtinTotal, setBuiltinTotal] = useState(0);
  const [page, setPage] = useState(1); const [pageSize, setPageSize] = useState(20);
  const [loadError, setLoadError] = useState("");
  const [chooserOpen, setChooserOpen] = useState(false);
  const [folders, setFolders] = useState<ResumeFolder[]>([]); const [folderOrder, setFolderOrder] = useState<string[]>([]);
  const [foldersLoading, setFoldersLoading] = useState(false); const [foldersError, setFoldersError] = useState("");
  const [folderManagerOpen, setFolderManagerOpen] = useState(false);
  const [exportOpen, setExportOpen] = useState(false);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [detail, setDetail] = useState<{ id: string; name: string; engagementID?: string; tab: string } | null>(null);
  const [deleting, setDeleting] = useState<Resume | null>(null);
  const generation = useRef(0);
  const folderGeneration = useRef(0);
  /** reloadFolders 刷新当前账号可见收藏夹及人数，删除当前筛选收藏夹后恢复全部简历。 */
  async function reloadFolders() {
    const current = ++folderGeneration.current;
    setFoldersLoading(true); setFoldersError("");
    try {
      const next = await loadResumeFolders();
      if (current !== folderGeneration.current) return;
      setFolders(next);
      const selectedID = new URLSearchParams(queryText).get("folder_id");
      if (selectedID && !next.some((folder) => folder.id === selectedID)) navigateQuery({ ...readFilters(new URLSearchParams(queryText)), folder_id: "" });
    } catch (cause) { if (current === folderGeneration.current) setFoldersError(cause instanceof Error ? cause.message : "收藏夹没读出来，请重试。"); }
    finally { if (current === folderGeneration.current) setFoldersLoading(false); }
  }
  /** refreshLibrary 简历或收藏夹变动后同时更新列表和收藏夹人数。 */
  function refreshLibrary() { void load(); void reloadFolders(); }
  /** finishDeletion 立即移除已核实删除的简历，关闭对应详情并重读当前筛选和收藏夹人数。 */
  function finishDeletion(id: string) {
    setDeleting(null);
    setDetail((open) => open?.id === id ? null : open);
    setItems((rows) => rows.filter((item) => item.id !== id));
    setTotal((value) => Math.max(0, value - 1));
    setRealTotal((value) => Math.max(0, value - 1));
    refreshLibrary();
  }
  /** load 读取当前 URL 对应的分页，并忽略晚返回的旧搜索结果。 */
  async function load(search = queryText) {
    const current = ++generation.current;
    const query = new URLSearchParams(search);
    const requestedPage = Number(query.get("page"));
    const nextPage = Number.isSafeInteger(requestedPage) && requestedPage > 0 ? requestedPage : 1;
    const nextSize = [10, 20, 50, 100].includes(Number(query.get("page_size"))) ? Number(query.get("page_size")) : 20;
    const request = new URLSearchParams({ page: String(nextPage), page_size: String(nextSize) });
    filterKeys.forEach((key) => { if (query.get(key)?.trim()) request.set(key, query.get(key)!.trim()); });
    setLoading(true); setLoadError("");
    try {
      const data = await cloudRequest(`/api/candidates?${request}`);
      if (current !== generation.current) return;
      const lastPage = Math.max(1, Math.ceil((Number(data.total) || 0) / nextSize));
      if (nextPage > lastPage && !data.candidates?.length) {
        query.set("page", String(lastPage));
        router.replace(`/admin/resumes?${query}`, { scroll: false });
        return;
      }
      setItems(data.candidates || []); setTotal(Number(data.total) || 0); setPage(nextPage); setPageSize(nextSize);
      setBuiltinTotal(Number(data.builtin_total) || 0); setRealTotal(data.real_total == null ? Number(data.total) || 0 : Number(data.real_total) || 0);
    } catch (cause) { if (current === generation.current) setLoadError(cause instanceof Error ? cause.message : "简历没读出来，请再试一次。"); }
    finally { if (current === generation.current) setLoading(false); }
  }
  useEffect(() => { void loadResumePositions().then(setPositions).catch((cause) => notify(cause.message || "岗位没读出来，可稍后刷新。", "warning")); }, []);
  useEffect(() => {
    try { setFolderOrder(folderPreferenceKey ? parseResumeFolderOrder(localStorage.getItem(folderPreferenceKey)) : []); }
    catch { setFolderOrder([]); }
    setFolders([]); void reloadFolders();
    return () => { folderGeneration.current += 1; };
  }, [folderPreferenceKey]);
  useEffect(() => { setFilters(readFilters(new URLSearchParams(queryText))); void load(queryText); }, [queryText]);
  useEffect(() => { if (params.get("resume_import_id")) setChooserOpen(true); }, [queryText]);
  /** updateFilter 只修改输入草稿，点击查询或回车才请求搜索。 */
  function updateFilter(key: keyof Filters, value = "") { setFilters((current) => ({ ...current, [key]: value })); }
  /** navigateQuery 写回查询与分页，同时保留本地端口和插件配对等独立参数。 */
  function navigateQuery(nextFilters: Filters, nextPage = 1, nextSize = pageSize) {
    const query = new URLSearchParams(queryText);
    filterKeys.forEach((key) => { query.delete(key); if (nextFilters[key].trim()) query.set(key, nextFilters[key].trim()); });
    query.set("page", String(nextPage)); query.set("page_size", String(nextSize));
    const next = query.toString();
    if (next === queryText) void load(next); else router.replace(`/admin/resumes?${next}`, { scroll: false });
  }
  /** resetFilters 清空筛选，恢复第一页，不清空任何简历。 */
  function resetFilters() { const empty = readFilters(new URLSearchParams()); setFilters(empty); navigateQuery(empty); }
  /** openDetails 在抽屉中阅读，保留当前查询和分页。 */
  function openDetails(item: Resume, tab = "resume") { setDetail({ id: item.id, name: item.candidate_name, engagementID: item.engagement_id, tab }); }
  /** selectFolder 立即筛选并按账号记录最近点击顺序，关闭缓存时仍可正常筛选。 */
  function selectFolder(id: string) {
    if (id) {
      const nextOrder = rememberResumeFolder(id, folderOrder, folders); setFolderOrder(nextOrder);
      try { if (folderPreferenceKey) localStorage.setItem(folderPreferenceKey, JSON.stringify(nextOrder)); } catch { /* 隐私模式禁用缓存时保留本次页面顺序。 */ }
    }
    const next = { ...appliedFilters, folder_id: id }; setFilters(next); navigateQuery(next);
  }
  /** closeAdd 清除消息携带的草稿入口，避免之后切换筛选时重复打开添加弹框。 */
  function closeAdd() {
    setChooserOpen(false);
    if (params.get("resume_import_id")) { const query = new URLSearchParams(queryText); query.delete("resume_import_id"); router.replace(`/admin/resumes?${query}`, { scroll: false }); }
  }
  const appliedFilters = readFilters(new URLSearchParams(queryText));
  return <>
    <ExtensionPairApproval />
    <div className={styles.noticeRow}>
      <Typography.Paragraph className={styles.privacyNotice} title={`请勿非法买卖简历。平台不会出售您的简历，分享权限由您掌握。浏览器插件支持${BROWSER_EXTENSION_SUPPORTED_PLATFORM_TEXT}。`}>
        <SafetyCertificateOutlined aria-hidden="true" /> 请勿非法买卖简历。平台不会出售您的简历，<span className={styles.privacyTail}>分享权限由您掌握。</span> 浏览器插件支持 {BROWSER_EXTENSION_SUPPORTED_PLATFORM_TEXT}。
      </Typography.Paragraph>
      <Link className={styles.extensionDownloadLink} href="/download#browser-extension" target="_blank" rel="noopener noreferrer">下载浏览器插件</Link>
    </div>
    <div className={`goodhr-compact-toolbar ${styles.toolbar}`} data-testid="resume-filters">
      <Flex gap={8} wrap className={styles.searchControls}>
        <Input aria-label="简历关键词" prefix={<SearchOutlined />} placeholder="姓名、公司、学校、职位" value={filters.q} onChange={(event) => updateFilter("q", event.target.value)} onPressEnter={() => navigateQuery(filters)} className={styles.keyword} />
        <Input aria-label="手机号搜索" placeholder="手机号 / 手机尾号" value={filters.phone} onChange={(event) => updateFilter("phone", event.target.value)} onPressEnter={() => navigateQuery(filters)} className={styles.phone} />
        <Select aria-label="岗位筛选" allowClear showSearch optionFilterProp="label" placeholder="全部岗位" value={filters.position_id || undefined} onChange={(value) => updateFilter("position_id", value)} options={positions.map((item) => ({ value: item.id, label: item.name }))} className={styles.position} />
        <Select aria-label="来源筛选" allowClear placeholder="全部来源" value={filters.source_type || undefined} onChange={(value) => updateFilter("source_type", value)} options={sourceOptions} className={styles.source} />
        <Button type="primary" loading={loading} onClick={() => navigateQuery(filters)}>查询</Button><Button onClick={resetFilters}>重置</Button>
        <Button icon={<FilterOutlined />} type={moreFilters ? "text" : "default"} onClick={() => setMoreFilters((value) => !value)}>更多筛选</Button>
      </Flex>
      <Flex gap={8} className={`goodhr-toolbar-actions ${styles.toolbarActions}`}>
        <Button icon={<SettingOutlined aria-hidden="true" />} onClick={() => setSettingsOpen(true)}>设置</Button>
        <Button icon={<DownloadOutlined aria-hidden="true" />} onClick={() => setExportOpen(true)}>导出</Button>
        <Button type="primary" icon={<PlusOutlined aria-hidden="true" />} onClick={() => setChooserOpen(true)}>添加</Button>
      </Flex>
    </div>
    {moreFilters ? <div className={styles.moreFilters}>
      <Input aria-label="地区筛选" placeholder="当前 / 期望地区" value={filters.region} onChange={(event) => updateFilter("region", event.target.value)} />
      <Select aria-label="学历筛选" allowClear showSearch placeholder="学历" value={filters.education_level || undefined} onChange={(value) => updateFilter("education_level", value)} options={["博士", "硕士", "本科", "大专", "高中", "中专"].map((value) => ({ value, label: value }))} />
      <Input aria-label="工作年限筛选" placeholder="工作年限，如 5年" value={filters.work_years} onChange={(event) => updateFilter("work_years", event.target.value)} />
      <Input aria-label="求职状态筛选" placeholder="求职状态" value={filters.work_status} onChange={(event) => updateFilter("work_status", event.target.value)} />
      <Input aria-label="标签筛选" placeholder="标签" value={filters.tag} onChange={(event) => updateFilter("tag", event.target.value)} />
      <Input aria-label="入库人筛选" placeholder="入库人姓名 / 邮箱" value={filters.creator} onChange={(event) => updateFilter("creator", event.target.value)} />
      <label className={styles.dateField}>入库起始<Input aria-label="入库起始日期" type="date" value={filters.created_from} onChange={(event) => updateFilter("created_from", event.target.value)} /></label>
      <label className={styles.dateField}>入库截止<Input aria-label="入库截止日期" type="date" value={filters.created_to} onChange={(event) => updateFilter("created_to", event.target.value)} /></label>
    </div> : null}
    {loadError ? <Flex gap={8} style={{ marginBottom: 10 }}><Typography.Text type="danger">{loadError}</Typography.Text><Button size="small" onClick={() => void load()}>重试</Button></Flex> : null}
    <div className={styles.folderBar} data-testid="resume-folder-bar">
      <div className={styles.folderScroller} aria-label="简历收藏夹筛选">
        <Button size="small" className={styles.folderFilter} type={!appliedFilters.folder_id ? "primary" : "default"} aria-pressed={!appliedFilters.folder_id} onClick={() => selectFolder("")}>全部</Button>
        {orderResumeFolders(folders, folderOrder).map((folder) => <Button key={folder.id} size="small" className={styles.folderFilter} type={appliedFilters.folder_id === folder.id ? "primary" : "default"} aria-pressed={appliedFilters.folder_id === folder.id} title={`${folder.name} · ${folder.scope === "team" ? "团队可见" : "仅自己可见"}`} onClick={() => selectFolder(folder.id)}>{folder.name}<span className={styles.folderCount}>{Number(folder.candidate_count) || 0}</span></Button>)}
        {foldersLoading ? <Typography.Text type="secondary" className={styles.folderStatus}>收藏夹读取中</Typography.Text> : !folders.length && !foldersError ? <Typography.Text type="secondary" className={styles.folderStatus}>还没收藏夹，右边可以加</Typography.Text> : null}
        {foldersError ? <Button size="small" type="text" onClick={() => void reloadFolders()} title={foldersError}>收藏夹重试</Button> : null}
      </div>
      <Button size="small" type="text" className={styles.manageFolders} onClick={() => setFolderManagerOpen(true)}>管理收藏夹</Button>
    </div>
    <SectionPanel style={{ padding: 0, overflow: "hidden" }}>
      <Table<Resume> size="small" rowKey={(item) => item.id + (item.engagement_id || "")} dataSource={items} loading={loading} pagination={false} tableLayout="fixed" className={styles.resumeTable} scroll={{ x: 1450 }} onRow={(item) => ({ title: "双击打开简历", onDoubleClick: (event) => { if (event.target instanceof Element && event.target.closest("button,a,input,textarea,select,[role='button'],[role='checkbox'],[role='combobox'],.ant-select")) return; openDetails(item); } })} locale={{ emptyText: <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="这里暂时空空的，先加一份简历，我来认真记账。"><Button type="primary" onClick={() => setChooserOpen(true)}>添加简历</Button></Empty> }} columns={[
        { title: "候选人", key: "candidate", width: 300, render: (_, item) => {
          const attributes = [resumeAge(item), genderLabel(item.gender), item.education_level, workYearsLabel(item), item.expected_position || "期望职位待补充", item.expected_region || item.work_region || "地区待补充", salaryLabel(item), item.work_status || "求职状态待补充", ...(item.tags || []).slice(0, 3)].filter(Boolean);
          return <Flex gap={8} align="center"><Avatar size={32} src={resumeAvatarSource(item)} alt={`${item.candidate_name || "候选人"}头像`} style={{ flexShrink: 0 }}>{item.candidate_name?.slice(0, 1) || "人"}</Avatar><Flex vertical gap={2} className={styles.candidateSummary}>
            <Flex gap={8} align="center" className={styles.candidateHeading}><Button type="link" className={styles.nameButton} title={item.candidate_name || "未命名候选人"} onClick={() => openDetails(item)}>{item.candidate_name || "未命名候选人"}</Button><Typography.Text ellipsis={{ tooltip: item.phone }} className={styles.phoneText}>{item.phone || "手机号待补充"}</Typography.Text></Flex>
            <div className={styles.candidateAttributes}>{attributes.map((attribute, index) => <Typography.Text key={index} className={styles.candidateAttribute}>{attribute}</Typography.Text>)}</div>
          </Flex></Flex>;
        } },
        { title: "最近经历", key: "experience", width: 300, render: (_, item) => <Flex vertical gap={4}>{[...(item.work_experiences || []), ...(item.educations || [])].slice(0, 2).map((experience, index) => <Typography.Paragraph key={index} ellipsis={{ rows: 2, tooltip: experienceLabel(experience) }} className={styles.cellText}>{experience.company_name ? <strong className={styles.experienceCompany}>{experience.company_name}</strong> : null}{experience.company_name ? experienceLabel(experience).slice(experience.company_name.length) : experienceLabel(experience)}</Typography.Paragraph>)}{!item.work_experiences?.length && !item.educations?.length ? <Typography.Text type="secondary">经历待补充</Typography.Text> : null}</Flex> },
        { title: "岗位 / 推荐", key: "recommendation", width: 160, render: (_, item) => <Flex vertical gap={3}>{item.recommendations?.[0] ? <><Button type="link" className={styles.inlineButton} onClick={() => openDetails(item, "recommendations")}>{item.recommendations[0].position_name || "历史岗位"}</Button><Typography.Text type="secondary" className={styles.meta}>{stageLabel(item.recommendations[0].stage,item.recommendations[0].source_stage_label)}</Typography.Text></> : item.position_name ? <Typography.Text type="secondary" className={styles.meta}>自动任务 · {item.position_name}</Typography.Text> : <Typography.Text type="secondary" className={styles.meta}>还未推荐</Typography.Text>}</Flex> },
        { title: "最新备注", key: "note", width: 240, render: (_, item) => { const note = item.latest_note || item.notes?.[0]; return <Button type="text" className={styles.noteButton} onClick={() => openDetails(item, "notes")}><Flex vertical gap={3}><Typography.Paragraph ellipsis={{ rows: 2, tooltip: note?.content }} className={styles.cellText}>{note?.content || "还没备注，点这里记一条"}</Typography.Paragraph>{note ? <Typography.Text type="secondary" className={styles.meta} title={note.created_at ? `保存于 ${recordTime(note.created_at)}` : undefined}>{note.author_name || note.author_email || "未记录操作人"} · {(note.occurred_at || note.created_at) ? recordTime(note.occurred_at || note.created_at) : ""}</Typography.Text> : null}</Flex></Button>; } },
        { title: "创建时间", key: "created_at", width: 190, render: (_, item) => <Flex vertical gap={3}><Typography.Text className={styles.meta}>{recordTime(item.created_at)}</Typography.Text><Space wrap size={[2, 2]}><Tag>{sourceLabel(item.source_type, item.platform_id)}</Tag>{item.platform_id ? <Tag>{sourceLabel(item.platform_id)}</Tag> : null}{(item.sources?.length || 0) > 1 ? <Typography.Text className={styles.meta}>{item.sources!.length} 个来源</Typography.Text> : null}</Space><Typography.Text type="secondary" ellipsis={{ tooltip: item.creator_name || item.user_email }} className={styles.meta}>{item.creator_name || item.user_email || "创建人待补充"}</Typography.Text></Flex> },
        { title: "操作", key: "actions", width: 80, fixed: "right", render: (_, item) => isReadOnlyResume(item) ? <Typography.Text type="secondary" className={styles.meta}>只读示例</Typography.Text> : <Flex vertical gap={0} className={styles.rowActions}><Button type="link" size="small" onClick={() => openDetails(item, "notes")}>备注</Button><Button type="link" size="small" onClick={() => openDetails(item, "recommendations")}>推荐</Button><Button type="link" size="small" onClick={() => openDetails(item, "recruitment")}>面试</Button></Flex> },
      ]} />
      <Flex wrap gap={12} justify="space-between" align="center" className={`goodhr-table-pagination ${styles.pagination}`}><Typography.Text type="secondary">共 {realTotal} 份简历{builtinTotal ? ` · 另有 ${builtinTotal} 份内置示例` : ""}</Typography.Text><Pagination current={page} total={total} pageSize={pageSize} showSizeChanger pageSizeOptions={[10, 20, 50, 100]} onChange={(next, size) => navigateQuery(appliedFilters, size !== pageSize ? 1 : next, size)} /></Flex>
    </SectionPanel>
    <ResumeAddDialog open={chooserOpen} initialTaskID={params.get("resume_import_id") || ""} positions={positions} onClose={closeAdd} onChanged={refreshLibrary} onSaved={(item) => { closeAdd(); refreshLibrary(); openDetails(item); }} />
    <ResumeFolderManager open={folderManagerOpen} onClose={() => setFolderManagerOpen(false)} onChanged={refreshLibrary} />
    {exportOpen && <ResumeExportDialog filters={appliedFilters} onClose={() => setExportOpen(false)} />}
    <ResumeLibrarySettingsDialog open={settingsOpen} onClose={() => setSettingsOpen(false)} />
    <AdminDialog variant="detail" open={Boolean(detail)} onClose={() => setDetail(null)} title={detail?.name || "简历详情"} showCancel={false}>
      {detail ? <><Link className={styles.standaloneLink} href={`/admin/resumes/detail?candidate_id=${encodeURIComponent(detail.id)}${detail.engagementID ? `&engagement_id=${encodeURIComponent(detail.engagementID)}` : ""}&return_to=${encodeURIComponent(`/admin/resumes?${queryText}`)}`}>单独打开</Link><ResumeWorkspace candidateID={detail.id} engagementID={detail.engagementID} initialTab={detail.tab} positions={positions} onChanged={refreshLibrary} onRequestDelete={setDeleting} /></> : null}
    </AdminDialog>
    {deleting ? <ResumeDeleteDialog candidate={deleting} onClose={() => setDeleting(null)} onDeleted={finishDeletion}
      onRecheck={() => { setDeleting(null); setDetail(null); refreshLibrary(); }} /> : null}
  </>;
}
