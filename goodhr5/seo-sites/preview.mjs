/** 文件作用：在回环地址按独立端口预览五站，用于本机视觉及浏览器回归。 */
import http from "node:http";
import {readFile} from "node:fs/promises";
import {fileURLToPath,pathToFileURL} from "node:url";
import {extname,join} from "node:path";
import {sites} from "./shared/catalog.mjs";

const root=fileURLToPath(new URL("./dist/",import.meta.url));
const types={".html":"text/html",".css":"text/css",".js":"text/javascript",".webp":"image/webp",".png":"image/png",".jpg":"image/jpeg",".txt":"text/plain",".xml":"application/xml"};

/** preview 将请求限定在已经生成的单站目录，未知路径保留 404 响应。 */
export async function preview(site,port=0) {
  const server=http.createServer(async(req,res)=>{
    const path=req.url.split("?")[0];
    if(!/^\/[a-zA-Z0-9./-]*$/.test(path)||path.includes("..")) return res.writeHead(400).end();
    const target=path.endsWith("/")?path+"index.html":path;
    try {
      const data=await readFile(join(root,site.id,target));
      const type=types[extname(target)]||"application/octet-stream";
      res.writeHead(200,{"Content-Type":type+(type.startsWith("image")?"":"; charset=utf-8"),"Cache-Control":"no-store"}).end(data);
    } catch {
      res.writeHead(404).end("404");
    }
  });
  await new Promise((resolve,reject)=>server.once("error",reject).listen(port,"127.0.0.1",resolve));
  const url=`http://127.0.0.1:${server.address().port}`;
  return {url,server};
}
if (process.argv[1] && import.meta.url===pathToFileURL(process.argv[1]).href) {
  for (const [index,site] of sites.entries()) {
    const {url}=await preview(site,Number(process.env.PORT||4321)+index);
    console.log(site.name,url);
  }
}
