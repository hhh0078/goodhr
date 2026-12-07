// 本文件限定30天清理只处理自动回复来源的简历，保护同来源成员已取得的手机号。
package httpapi

// retentionCloudSourceRelationSQL 只把精确云端编号、链接或平台原生来源相同的成员缓存关联到别名cp，不按姓名扩大清理范围。
const retentionCloudSourceRelationSQL = `(c.payload#>>'{online_profile,candidate_id}'=cp.id::text
 OR EXISTS(SELECT 1 FROM auto_reply_cloud_entities l WHERE l.tenant_id=c.tenant_id AND l.user_id=c.user_id AND l.kind='cloud_links' AND l.id='candidate:'||c.id AND l.payload->>'value'=cp.id::text)
 OR EXISTS(SELECT 1 FROM auto_reply_cloud_entities i WHERE i.tenant_id=c.tenant_id AND i.user_id=c.user_id AND i.kind='identities' AND i.payload->>'candidate_id'=c.id AND coalesce(i.payload->>'platform_candidate_id','')<>'' AND
 ((i.payload->>'platform_id'=cp.source_platform_id AND i.payload->>'platform_candidate_id'=cp.source_platform_candidate_id)
 OR EXISTS(SELECT 1 FROM candidate_profile_sources s WHERE s.tenant_id=cp.tenant_id AND s.candidate_id=cp.id AND s.platform_id=i.payload->>'platform_id' AND s.platform_candidate_id=i.payload->>'platform_candidate_id'))))`

// retentionEligibleSQL 选取和删除锁内复核使用同一条件。只按创建时间计龄，不因重新沟通或修改而延期。
const retentionEligibleSQL = `cp.created_at < $1 AND cp.normalized_phone='' AND btrim(cp.phone)=''
 AND EXISTS (SELECT 1 FROM candidate_profile_sources s WHERE s.tenant_id=cp.tenant_id AND s.candidate_id=cp.id
   AND s.source_type='automatic' AND s.platform_id=cp.source_platform_id AND s.platform_candidate_id=cp.source_platform_candidate_id
   AND ((jsonb_typeof(s.online_profile)='object' AND s.online_profile<>'{}'::jsonb)
    OR EXISTS(SELECT 1 FROM candidate_engagements g WHERE g.tenant_id=cp.tenant_id AND g.candidate_id=cp.id AND g.status='auto_reply')))
 AND NOT EXISTS(SELECT 1 FROM auto_reply_cloud_entities c WHERE c.tenant_id=cp.tenant_id AND c.kind='candidates'
 AND (btrim(coalesce(c.payload->>'Phone',''))<>'' OR btrim(coalesce(c.payload->>'phone',''))<>'') AND ` + retentionCloudSourceRelationSQL + `)`
