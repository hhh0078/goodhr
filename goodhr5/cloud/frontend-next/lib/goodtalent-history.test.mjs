/** 文件作用：验证迁入推荐在相同历史时间下仍按来源顺序选最新记录，普通历史保持兼容。 */
import assert from 'node:assert/strict';
import test from 'node:test';
import { latestRecommendationEvent, stageLabel } from './resume-types.ts';

test('迁入历史时间相同，正序和倒序都选择原数组最后一步',()=>{
 const first={id:'first',source_order:0,occurred_at:'2026-12-04T09:00:00Z',created_at:'2026-12-04T09:00:00Z'};
 const last={...first,id:'last',source_order:1};
 assert.equal(latestRecommendationEvent([first,last])?.id,'last');
 assert.equal(latestRecommendationEvent([last,first])?.id,'last');
 assert.equal(stageLabel('goodtalent:custom','客户自定义面试'),'客户自定义面试');
 assert.equal(stageLabel('offer'),'Offer');
});
