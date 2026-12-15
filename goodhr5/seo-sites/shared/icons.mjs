/** 文件作用：提供站点导航与招聘动作的轻量线性矢量图标。 */
const paths = {
  arrow:"M4 12h16m-7-7 7 7-7 7", out:"M5 19 19 5M6 5h13v13",
  menu:"M3 6h18M3 12h18M3 18h18",close:"m5 5 14 14M19 5 5 19",
  plus:"M5 12h14M12 5v14",down:"m5 9 7 7 7-7",
  check:"m4 13 5 5L20 6", copy:"M8 9a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v11a2 2 0 0 1-2 2h-9a2 2 0 0 1-2-2zM4 17a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2",
  search:"M18 10.5a7.5 7.5 0 1 1-15 0 7.5 7.5 0 0 1 15 0ZM16 16l5 5M8 13c1-2 4-2 5 0M12 8.5a1.5 1.5 0 1 1-3 0 1.5 1.5 0 1 1 3 0Z",
  chat:"M6 19 3 21l1-6a9 9 0 0 1-1-4c0-4.5 4-8 9-8s9 3.5 9 8-4 8-9 8a10 10 0 0 1-4-.8L6 19ZM8 10v1m4-1v1m4-1v1",
  folder:"M2 8V6a2 2 0 0 1 2-2h5l3 3h8a2 2 0 0 1 2 2v9c0 1-1 2-2 2H4a2 2 0 0 1-2-2V8Zm1 2h18m-13 4h6",
  file:"M13 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V9l-7-7v7h7M8 13h8m-8 4h6",
  spark:"M10 4c.9 6 2 8 8 9-6 1-7.1 3-8 9-1-6-2-8-8-9 6-1 7-3 8-9Zm8-3v6m-3-3h6m-2 13v5m-2.5-2.5h5",
  send:"m2.5 10 19-7.5-7 19-3.4-8.7L2.5 10ZM11 13 21 3",
  book:"M12 6Q8 3 2 5v14q6-2 10 1 4-3 10-1V5q-6-2-10 1v14",
  download:"M12 3v12m-5-5 5 5 5-5M3 15v4q0 2 2 2h14q2 0 2-2v-4"
};
/** icon 从内置白名单输出图标，装饰图形不重复朗读。 */
export function icon(name) {
  return `<svg aria-hidden="true" width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.85" stroke-linecap="round" stroke-linejoin="round"><path d="${paths[name]}"/></svg>`;
}
