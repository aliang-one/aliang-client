// 数据与隐私弹层 i18n 完备性(spec 2026-11-27 §6.1):zh/en 同键、政策文本四要点齐全。
import { describe, expect, it } from 'vitest';
import zh from '../../../i18n/zh.js';
import en from '../../../i18n/en.js';

const REQUIRED = [
  'dataPrivacy_title',
  'dataPrivacy_memory_title',
  'dataPrivacy_memory_body',
  'dataPrivacy_devices_title',
  'dataPrivacy_devices_body',
  'dataPrivacy_delete_title',
  'dataPrivacy_delete_body',
  'dataPrivacy_policy_title',
  'dataPrivacy_policy_body',
];

describe('dataPrivacy i18n 完备性', () => {
  it('zh/en 同键非空', () => {
    for (const key of REQUIRED) {
      expect(String(zh[key] || '')).not.toBe('');
      expect(String(en[key] || '')).not.toBe('');
    }
  });
  it('zh 政策文本覆盖四要点(上传时机/第三方模型/关闭保留/删除通道)', () => {
    const body = zh.dataPrivacy_memory_body + zh.dataPrivacy_delete_body + zh.dataPrivacy_policy_body;
    expect(body).toContain('自动上传');
    expect(body).toContain('模型服务');
    expect(body).toContain('不会删除');
    expect(body).toContain('删除云端记忆');
  });
  it('en 政策文本覆盖四要点(上传时机/第三方模型/关闭保留/删除通道)', () => {
    const body = en.dataPrivacy_memory_body + en.dataPrivacy_delete_body + en.dataPrivacy_policy_body;
    expect(body).toContain('automatically uploaded');
    expect(body).toContain('third-party LLM providers');
    expect(body).toContain('kept until you delete');
    expect(body).toContain('Delete cloud memory');
  });
});
