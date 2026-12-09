// 本文件保存客户冲突的明确新建或同批合并计划，保留冻结原文，直到正式写入阶段才创建真实客户。
package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
)

type gtResolution struct {
	Kind   string  `json:"entity_type"`
	ID     string  `json:"source_id"`
	Action string  `json:"resolution"`
	Target string  `json:"target_id"`
	Name   *string `json:"customer_name"`
	Code   *string `json:"customer_code"`
	Source string  `json:"target_source_id"`
}

// gtCustomerPayload 仅投影用户确认的新名称和编码，不修改原始载荷及其摘要。
func gtCustomerPayload(item gtItem) map[string]any {
	if item.Kind != "customers" || item.CustomerPlan.Action != "create_customer" {
		return item.Payload
	}
	p := map[string]any{}
	for key, value := range item.Payload {
		p[key] = value
	}
	p["name"], p["code"] = item.CustomerPlan.Name, item.CustomerPlan.Code
	return p
}

// gtRelatedCustomers 只允许对源快照同名或同非空编码的客户明确合并，不以模糊名称推测。
func gtRelatedCustomers(a, b map[string]any) bool {
	nameA, nameB := strings.ToLower(strings.TrimSpace(gtText(a, "name"))), strings.ToLower(strings.TrimSpace(gtText(b, "name")))
	codeA, codeB := strings.ToLower(strings.TrimSpace(gtText(a, "code"))), strings.ToLower(strings.TrimSpace(gtText(b, "code")))
	return (nameA != "" && nameA == nameB) || (codeA != "" && codeA == codeB)
}

// gtCheckCustomerPlan 检查计划结构和同批新建根，禁止自引用、跨批次引用或循环合并。
func gtCheckCustomerPlan(item gtItem, index map[string]gtItem) error {
	plan := item.CustomerPlan
	switch plan.Action {
	case "":
		return nil
	case "create_customer":
		if strings.TrimSpace(plan.Name) == "" || len([]rune(plan.Name)) > 160 || len([]rune(plan.Code)) > 64 {
			return gtFail(422, "INVALID_CUSTOMER_PLAN", "请填写客户名称，名称不超过160字，编码不超过64字")
		}
	case "merge_customer":
		root, ok := index[gtKey("customers", plan.Source)]
		if !ok || root.ID == item.ID || root.CustomerPlan.Action != "create_customer" || !gtRelatedCustomers(item.Payload, root.Payload) {
			return gtFail(422, "INVALID_CUSTOMER_PLAN", "只能合并到本批同名或同编码、已明确新建的客户")
		}
	default:
		return gtFail(422, "INVALID_CUSTOMER_PLAN", "这个客户处理方式暂不支持")
	}
	return nil
}

// saveCustomerPlan 原子保存已确认的客户计划；合并根必须在同一请求中明确新建，不能用已有客户冒充本批新增。
func (s *GoodTalentService) saveCustomerPlan(ctx context.Context, tx *sql.Tx, b gtBatch, resolution gtResolution, creates map[string]bool, payload []byte, code string, old gtCustomerPlan) error {
	if resolution.Kind != "customers" || (code != "DUPLICATE_CONFLICT" && old.Action == "") {
		return gtFail(422, "INVALID_CUSTOMER_PLAN", "请只处理预检明确提示的客户重复项")
	}
	var mapped bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM goodtalent_mappings WHERE integration_id=$1 AND source_instance=$2 AND source_tenant=$3 AND target_tenant=$4 AND entity_type='customers' AND source_id=$5 AND active)`, b.Integration, b.Instance, b.SourceTenant, b.Tenant, resolution.ID).Scan(&mapped); err != nil {
		return err
	}
	if mapped {
		return gtFail(409, "CUSTOMER_PLAN_CHANGED", "这条来源已有接收记录，请明确复用，不能再次新建")
	}
	plan := gtCustomerPlan{Action: resolution.Action}
	switch resolution.Action {
	case "create_customer":
		if resolution.Name == nil || resolution.Code == nil {
			return gtFail(422, "INVALID_CUSTOMER_PLAN", "请明确填写客户名称和编码；编码可留空")
		}
		plan.Name, plan.Code = strings.TrimSpace(*resolution.Name), strings.TrimSpace(*resolution.Code)
		if err := gtCheckCustomerPlan(gtItem{CustomerPlan: plan}, nil); err != nil {
			return err
		}
	case "merge_customer":
		if resolution.Source == resolution.ID || !creates[resolution.Source] {
			return gtFail(422, "INVALID_CUSTOMER_PLAN", "请在同次确认中选择一条新建客户作为合并目标")
		}
		var rootRaw []byte
		if err := tx.QueryRowContext(ctx, `SELECT payload FROM goodtalent_items WHERE batch_id=$1 AND entity_type='customers' AND source_id=$2`, b.ID, resolution.Source).Scan(&rootRaw); err != nil {
			return gtFail(422, "INVALID_CUSTOMER_PLAN", "本批未找到选择的新建客户")
		}
		p, err := gtPayload(payload)
		if err != nil {
			return err
		}
		root, err := gtPayload(rootRaw)
		if err != nil {
			return err
		}
		if !gtRelatedCustomers(p, root) {
			return gtFail(422, "INVALID_CUSTOMER_PLAN", "两条来源客户的名称或非空编码不同，请分别新建或核对")
		}
		plan.Source = resolution.Source
	default:
		return gtFail(422, "INVALID_CUSTOMER_PLAN", "这个客户处理方式暂不支持")
	}
	_, err := tx.ExecContext(ctx, `UPDATE goodtalent_items SET customer_plan=$4,resolution_id='' WHERE batch_id=$1 AND entity_type=$2 AND source_id=$3`, b.ID, resolution.Kind, resolution.ID, gtJSON(plan))
	return err
}

// customerConflictDetails 在关闭主结果集后读取源内关联选项，只返回当前批次名称编码和源编号。
func customerConflictDetails(ctx context.Context, tx *sql.Tx, batch string, conflicts []map[string]any) error {
	for _, conflict := range conflicts {
		if conflict["entity_type"] != "customers" {
			continue
		}
		var raw, planRaw []byte
		if err := tx.QueryRowContext(ctx, `SELECT payload,customer_plan FROM goodtalent_items WHERE batch_id=$1 AND entity_type='customers' AND source_id=$2`, batch, conflict["source_id"]).Scan(&raw, &planRaw); err != nil {
			return err
		}
		p, err := gtPayload(raw)
		if err != nil {
			return err
		}
		var plan gtCustomerPlan
		if err = json.Unmarshal(planRaw, &plan); err != nil {
			return err
		}
		effective := gtCustomerPayload(gtItem{gtRecord: gtRecord{Kind: "customers"}, Payload: p, CustomerPlan: plan})
		conflict["customer_name"], conflict["customer_code"] = gtText(effective, "name"), gtText(effective, "code")
		rows, err := tx.QueryContext(ctx, `SELECT source_id FROM goodtalent_items WHERE batch_id=$1 AND entity_type='customers' AND source_id<>$2 AND ((lower(btrim(payload->>'name'))=lower(btrim($3)) AND btrim($3)<>'') OR (btrim($4)<>'' AND lower(btrim(payload->>'code'))=lower(btrim($4)))) ORDER BY source_id`, batch, conflict["source_id"], gtText(p, "name"), gtText(p, "code"))
		if err != nil {
			return err
		}
		related := []string{}
		for rows.Next() {
			var id string
			if err = rows.Scan(&id); err != nil {
				break
			}
			related = append(related, id)
		}
		if err == nil {
			err = rows.Err()
		}
		rows.Close()
		if err != nil {
			return err
		}
		conflict["related_customer_source_ids"] = related
	}
	return nil
}
