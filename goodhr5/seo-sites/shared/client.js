/** 文件作用：处理导航、模板预览与复制，所有价格均由服务端写入 HTML。 */

const menu = document.querySelector("#menu");
const nav = document.querySelector("#nav");

/** setMenu 在小屏幕同步控制导航可见性和辅助阅读状态。 */
function setMenu(open) {
  menu.setAttribute("aria-expanded",String(open));
  menu.setAttribute("aria-label",open?"收起导航":"展开导航");
  nav.classList.toggle("open",open);
}
menu.addEventListener("click",()=>setMenu(!nav.classList.contains("open")));
document.addEventListener("click",event=>{
  if (!menu.contains(event.target)) setMenu(false);
});
document.addEventListener("keydown",event=>{
  if (event.key==="Escape" && nav.classList.contains("open")) {
    setMenu(false);
    menu.focus();
  }
});

/** markLocation 在使用页内锚点及前进后退时更新选中项。 */
function markLocation() {
  const question=/^#question-\d+$/.test(location.hash) ? document.getElementById(location.hash.slice(1)) : null;
  if (question instanceof HTMLDetailsElement) question.open=true;
  const current=location.pathname.startsWith("/guides/") ? "/guides/" : question ? "/#faq" : location.pathname + location.hash;
  for (const a of nav.querySelectorAll("a")) {
    if (a.getAttribute("href")===current) a.setAttribute("aria-current","page");
    else a.removeAttribute("aria-current");
  }
}
markLocation();
window.addEventListener("hashchange",markLocation);

/** initTool 模板只读取当前页面中的输入，留空时明确提示待补充。 */
function initTool(output) {
  const inputs=Array.from(document.querySelectorAll(".tool input"));
  const status=document.querySelector("#status");
  /** refresh 按用户输入填充模板，纯文本输出避免解释为 HTML。 */
  function refresh() {
    output.value=output.dataset.format.replace(/\{(\d+)\}/g,(_,i)=>inputs[i].value.trim()||"【待补充】");
    status.textContent="";
  }
  inputs.forEach(input=>input.addEventListener("input",refresh));
  document.querySelector("#reset").addEventListener("click",()=>{
    inputs.forEach(input=>{input.value=input.defaultValue;});
    refresh();
  });
  document.querySelector("#copy").addEventListener("click",async()=>{
    if(!output.value.trim()) {status.textContent="草稿还是空的，可以先恢复示例。";return;}
    try {
      await navigator.clipboard.writeText(output.value);
      status.textContent="已复制，请核对内容后再使用。";
    } catch {
      output.select();
      status.textContent="草稿已选中，请用系统菜单复制。";
    }
  });
}
const output=document.querySelector("#output");
if (output) initTool(output);
