// 本文件将来源实体投影到GoodHR既有岗位、简历、客户和推荐；独立项目及成品附件使用明确的补充实体。
package httpapi

import (
	"context"
	"database/sql"
	"fmt"
)

// insert 仅新增受限业务表，所有业务外键先从本团队来源映射解析，账号快照永不创建登录账号。
func (s *GoodTalentService) insert(ctx context.Context, tx *sql.Tx, b gtBatch, item gtItem) (table, id string, created bool, err error) {
	p := item.Payload
	table = gtTable(item.Kind)
	created = true
	if table == "" {
		if item.Kind == "files" {
			_, err = tx.ExecContext(ctx, `UPDATE goodtalent_files SET file_name=$3,content_type=$4 WHERE batch_id=$1 AND source_id=$2 AND verified`, b.ID, item.ID, gtText(p, "fileName"), firstNonEmpty(gtText(p, "contentType"), "application/octet-stream"))
		}
		return "", item.ID, true, err
	}
	id, err = gtNewID(ctx, tx)
	if err != nil {
		return
	}
	// lookup 只解析冻结源编号，不信任来源指定的目标UUID。
	lookup := func(kind, field string) string {
		if err != nil {
			return ""
		}
		var value string
		value, err = gtMapped(ctx, tx, b, kind, gtText(p, field))
		if err != nil {
			err = gtFail(422, "MISSING_REFERENCE", "依赖项尚未成功落库，请按来源编号核对")
		}
		return value
	}
	switch item.Kind {
	case "customers", "projects", "jobs", "candidates", "labels":
		var ownerID, email string
		ownerID, email, err = s.owner(ctx, tx, b, firstNonEmpty(gtText(p, "ownerId"), gtText(p, "creatorId")))
		if err != nil {
			return
		}
		switch item.Kind {
		case "customers":
			customer := HeadhunterCustomer{ID: id, TenantID: b.Tenant, Name: gtText(p, "name"), ShortName: gtText(p, "shortName"), Code: gtText(p, "code"), Industry: gtText(p, "industry"), Scale: gtText(p, "scale"), City: gtText(p, "city"), Status: gtText(p, "status"), Source: gtText(p, "source"), OwnerEmail: email, Remark: gtText(p, "remark"), Revision: 1, CreatedAt: gtTime(p, "createdAt"), UpdatedAt: gtTime(p, "updatedAt", "createdAt"), Contacts: []HeadhunterContact{}, Contracts: []HeadhunterContract{}}
			if contacts, ok := p["contacts"].([]any); ok {
				for _, v := range contacts {
					if contact, ok := v.(map[string]any); ok {
						customer.Contacts = append(customer.Contacts, HeadhunterContact{Name: gtText(contact, "name"), Position: gtText(contact, "position"), Phone: gtText(contact, "phone"), Email: gtText(contact, "email")})
					}
				}
			}
			if len(customer.Contacts) == 0 && (gtText(p, "contactName") != "" || gtText(p, "contactPhone") != "") {
				customer.Contacts = append(customer.Contacts, HeadhunterContact{Name: gtText(p, "contactName"), Phone: gtText(p, "contactPhone"), Email: gtText(p, "contactEmail")})
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO headhunter_customers(id,tenant_id,name,code,owner_email,status,payload,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, id, b.Tenant, customer.Name, customer.Code, email, customer.Status, gtJSON(customer), customer.CreatedAt, customer.UpdatedAt)
		case "projects":
			_, err = tx.ExecContext(ctx, `INSERT INTO headhunter_projects(id,tenant_id,owner_email,payload,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6)`, id, b.Tenant, email, string(item.Raw), gtTime(p, "createdAt"), gtTime(p, "updatedAt", "createdAt"))
		case "jobs":
			customer := lookup("customers", "customerId")
			if err != nil {
				return
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO positions(id,user_id,platform_id,name,description,customer_id,business_config,automation_configured,is_open,created_at,updated_at) SELECT $1,$2,'',$3,$4,c.id,$6,false,$7,$8,$9 FROM headhunter_customers c JOIN users u ON u.id=$2 WHERE c.id=$5 AND c.tenant_id=$10 AND u.tenant_id=$10 AND u.status='active'`, id, ownerID, gtText(p, "title"), gtText(p, "description"), customer, string(item.Raw), gtText(p, "status") == "open", gtTime(p, "createdAt"), gtTime(p, "updatedAt", "createdAt"), b.Tenant)
		case "candidates":
			fields := gtSourceFields(p)
			fields["platform_id"] = "goodtalent"
			fields["platform_candidate_id"] = b.Instance + ":" + b.SourceTenant + ":" + item.ID
			err = lockCandidateDeletion(ctx, tx, b.Tenant, false)
			if err != nil {
				return
			}
			err = rejectPurgedKey(ctx, tx, b.Tenant, "source", purgeSourceHash("goodtalent", fields["platform_candidate_id"].(string)))
			if err != nil {
				return
			}
			if phone := gtPhone(gtText(p, "phone")); phone != "" {
				err = rejectPurgedKey(ctx, tx, b.Tenant, "phone", purgeDigest(b.Tenant, phone))
				if err != nil {
					return
				}
			}
			err = candidateWriteTx(ctx, tx, CandidateLibraryScope{TenantID: b.Tenant, UserEmail: email, IsAdmin: true}, ownerID, id, PositionCandidate{}, fields, true)
			if err != nil {
				return
			}
			err = candidateSaveSourceTx(ctx, tx, b.Tenant, id, fields)
			if err == nil {
				_, err = tx.ExecContext(ctx, `UPDATE candidate_profiles SET created_at=$2,updated_at=$3,normalized_phone=$4 WHERE id=$1`, id, gtTime(p, "createdAt"), gtTime(p, "updatedAt", "createdAt"), gtPhone(gtText(p, "phone")))
			}
		case "labels":
			_, err = tx.ExecContext(ctx, `INSERT INTO candidate_tags(id,tenant_id,name,scope,created_by_email,created_at,updated_at,color,sort_order) VALUES($1,$2,$3,'team',$4,$5,$6,$7,$8)`, id, b.Tenant, gtText(p, "name"), email, gtTime(p, "createdAt"), gtTime(p, "updatedAt", "createdAt"), gtText(p, "color"), int(gtNumber(p, "sortOrder")))
		}
	case "label_assignments":
		candidate, tag := lookup("candidates", "candidateId"), lookup("labels", "labelId")
		if err != nil {
			return
		}
		id = candidate + ":" + tag
		var result sql.Result
		result, err = tx.ExecContext(ctx, `INSERT INTO candidate_tag_links(tenant_id,candidate_id,tag_id,created_at) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, b.Tenant, candidate, tag, gtTime(p, "createdAt"))
		if err == nil {
			n, _ := result.RowsAffected()
			created = n == 1
		}
	case "notes":
		kind := gtEntityKind(gtText(p, "entityType"))
		target := lookup(kind, "entityId")
		if err != nil {
			return
		}
		var email, name string
		email, name, err = s.author(ctx, tx, b, p, "creatorId")
		if err != nil {
			return
		}
		if gtText(p, "communicatorName") != "" {
			name = gtText(p, "communicatorName")
		}
		if kind == "candidates" {
			table = "candidate_notes"
			_, err = tx.ExecContext(ctx, `INSERT INTO candidate_notes(id,tenant_id,candidate_id,content,author_email,author_name,occurred_at,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, id, b.Tenant, target, gtText(p, "content"), email, name, gtTime(p, "occurredAt", "createdAt"), gtTime(p, "createdAt"))
		} else {
			_, err = tx.ExecContext(ctx, `INSERT INTO goodtalent_business_notes(id,tenant_id,entity_type,entity_id,content,author_email,author_name,occurred_at,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, id, b.Tenant, kind, target, gtText(p, "content"), email, name, gtTime(p, "occurredAt", "createdAt"), gtTime(p, "createdAt"))
		}
	case "recommendations":
		candidate, position, customer := lookup("candidates", "candidateId"), lookup("jobs", "jobId"), lookup("customers", "customerId")
		if err != nil {
			return
		}
		var email, name, label string
		email, name, err = s.author(ctx, tx, b, p, "ownerId")
		if err != nil {
			return
		}
		label, err = gtNodeName(ctx, tx, b, gtText(p, "nodeId"))
		if err != nil {
			return
		}
		var result sql.Result
		result, err = tx.ExecContext(ctx, `INSERT INTO candidate_recommendations(id,tenant_id,candidate_id,position_id,position_key,position_name,stage,source_stage_label,author_email,author_name,created_at,updated_at) SELECT $1,$2,$3,p.id,p.id::text,p.name,$5,$6,$7,$8,$9,$10 FROM positions p JOIN users u ON u.id=p.user_id WHERE p.id=$4 AND u.tenant_id=$2 AND p.customer_id=$11`, id, b.Tenant, candidate, position, "goodtalent:"+gtText(p, "nodeId"), label, email, name, gtTime(p, "recommendedAt", "createdAt"), gtTime(p, "lastFollowAt", "updatedAt", "createdAt"), customer)
		if err == nil {
			n, _ := result.RowsAffected()
			if n != 1 {
				err = gtFail(409, "CUSTOMER_REFERENCE_MISMATCH", "目标岗位与客户关系已变化，请核对")
			}
		}
	case "recommendation_events":
		rec := lookup("recommendations", "recommendationId")
		if err != nil {
			return
		}
		var email, name, label string
		email, name, err = s.author(ctx, tx, b, p, "operatorId")
		if err != nil {
			return
		}
		label, err = gtNodeName(ctx, tx, b, gtText(p, "nodeId"))
		if err != nil {
			return
		}
		from := ""
		if index := gtNumber(p, "index"); index > 0 {
			var prior string
			_ = tx.QueryRowContext(ctx, `SELECT payload->>'nodeId' FROM goodtalent_items WHERE batch_id=$1 AND entity_type='recommendation_events' AND payload->>'recommendationId'=$2 AND (payload->>'index')::numeric=$3`, b.ID, gtText(p, "recommendationId"), index-1).Scan(&prior)
			if prior != "" {
				from = "goodtalent:" + prior
			}
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO candidate_recommendation_events(id,recommendation_id,from_stage,to_stage,source_stage_label,content,author_email,author_name,occurred_at,created_at,source_order) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, id, rec, from, "goodtalent:"+gtText(p, "nodeId"), label, gtText(p, "remark"), email, name, gtTime(p, "time", "createdAt"), gtTime(p, "createdAt", "time"), int(gtNumber(p, "index")))
	case "recommendation_documents":
		rec := lookup("recommendations", "recommendationId")
		if err != nil {
			return
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO goodtalent_documents(id,tenant_id,recommendation_id,batch_id,file_source_id,payload,created_at) VALUES($1,$2,$3,$4,$5,$6,$7)`, id, b.Tenant, rec, b.ID, gtText(p, "fileId"), string(item.Raw), gtTime(p, "createdAt"))
	case "file_links":
		kind := gtEntityKind(gtText(p, "entityType"))
		target := lookup(kind, "entityId")
		if err != nil {
			return
		}
		var file any
		if gtText(p, "fileId") != "" {
			file = gtText(p, "fileId")
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO goodtalent_file_links(id,tenant_id,batch_id,file_source_id,entity_type,entity_id,usage,payload) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, id, b.Tenant, b.ID, file, kind, target, gtText(p, "usage"), string(item.Raw))
	default:
		err = fmt.Errorf("unsupported migration entity")
	}
	return
}
