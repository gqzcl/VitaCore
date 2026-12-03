// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import type { VitaCoreMcpClient } from '../api/mcpClient';
import type { KBCategory, KBImportResult } from '../api/types';
import { KBBundleModal } from './KBBundleModal';

const categories: KBCategory[] = [];
const bundle = JSON.stringify({
  categories: [{ slug: 'tech', code_prefix: 'TECH', name: '技术', description: '' }],
  items: [{ title: '导入条目', category_slug: 'tech' }],
});

function setup() {
  const callTool = vi.fn(async (_name: string, args: Record<string, unknown>) => ({
    result: {
      tenant_id: 'default',
      dry_run: args.dry_run === true,
      categories_upserted: 1,
      created: args.dry_run ? 0 : 1,
      updated: 0,
      skipped: 0,
      failed: 0,
      items: [],
    } satisfies KBImportResult,
  }));
  const client = { callTool } as unknown as VitaCoreMcpClient;
  const onClose = vi.fn();
  const onImported = vi.fn();
  render(
    <KBBundleModal
      client={client}
      tenant="tenant-a"
      categories={categories}
      initialCategory=""
      onClose={onClose}
      onImported={onImported}
    />
  );
  fireEvent.click(screen.getByRole('button', { name: '导入档案' }));
  fireEvent.change(screen.getByLabelText('粘贴 JSON'), { target: { value: bundle } });
  return { callTool, onImported };
}

describe('KBBundleModal formal import confirmation', () => {
  beforeEach(() => {
    HTMLDialogElement.prototype.showModal = function showModal() { this.setAttribute('open', ''); };
    HTMLDialogElement.prototype.close = function close() { this.removeAttribute('open'); };
  });

  afterEach(() => cleanup());

  it('runs the dry-run preview immediately when requested', async () => {
    const { callTool } = setup();

    fireEvent.click(screen.getByRole('button', { name: '预览导入' }));

    await waitFor(() => expect(callTool).toHaveBeenCalledTimes(1));
    expect(callTool.mock.calls[0][0]).toBe('kb_import_bundle');
    expect(callTool.mock.calls[0][1]).toMatchObject({ dry_run: true });
    expect(screen.queryByRole('dialog', { name: '确认正式导入档案包' })).toBeNull();
  });

  it('waits for confirmation and does not import when cancelled', async () => {
    const { callTool } = setup();
    fireEvent.click(screen.getByRole('button', { name: '预览导入' }));
    await waitFor(() => expect(callTool).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '应用导入' }));
    expect(screen.getByRole('dialog', { name: '确认正式导入档案包' })).toBeTruthy();
    expect(screen.getByText('冲突策略：skip（跳过）')).toBeTruthy();
    expect(screen.getByText('导入分类：1 个；档案条目：1 条')).toBeTruthy();
    expect(screen.getByText('目标租户：tenant-a')).toBeTruthy();
    expect(callTool).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByRole('button', { name: '取消 (Esc)' }));
    expect(screen.queryByRole('dialog', { name: '确认正式导入档案包' })).toBeNull();
    expect(callTool).toHaveBeenCalledTimes(1);
  });

  it('invokes the formal import only after confirmation', async () => {
    const { callTool, onImported } = setup();
    fireEvent.click(screen.getByRole('button', { name: '预览导入' }));
    await waitFor(() => expect(callTool).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '应用导入' }));
    fireEvent.click(screen.getByRole('button', { name: '写入数据库' }));

    await waitFor(() => expect(callTool).toHaveBeenCalledTimes(2));
    expect(callTool.mock.calls[1][0]).toBe('kb_import_bundle');
    expect(callTool.mock.calls[1][1]).toMatchObject({ dry_run: false });
    expect(onImported).toHaveBeenCalledTimes(1);
  });
});
