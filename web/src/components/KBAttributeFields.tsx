import React, { useId } from 'react';
import type { KBFieldSchema } from '../api/types';
import { readKBMetadata } from '../utils/kbSchema';

interface KBAttributeFieldsProps {
  fields: KBFieldSchema[];
  value: Record<string, unknown>;
  onChange: (field: KBFieldSchema, value: string) => void;
  filter?: boolean;
}

export function KBAttributeFields({ fields, value, onChange, filter = false }: KBAttributeFieldsProps) {
  const id = useId();
  return (
    <div className="vc-form-grid vc-kb-schema-fields">
      {fields.map((field, index) => {
        const fieldId = `${id}-${index}`;
        const raw = Object.hasOwn(value, field.key) ? value[field.key] : undefined;
        const text = typeof raw === 'string' || typeof raw === 'number' ? String(raw) : '';
        const required = !filter && Boolean(field.required);
        const options = field.options ?? [];
        return (
          <div className="vc-field" key={field.key}>
            <label className="vc-field-label" htmlFor={fieldId}>
              {field.label || field.key} {required && <span aria-hidden="true">*</span>}
            </label>
            {field.type === 'enum' ? (
              <select
                id={fieldId}
                className="vc-select"
                value={text}
                required={required}
                onChange={(event) => onChange(field, event.target.value)}
              >
                <option value="">{filter ? '不限' : '请选择'}</option>
                {text && !options.includes(text) && <option value={text}>{text}</option>}
                {[...new Set(options)].map((option) => <option key={option}>{option}</option>)}
              </select>
            ) : (
              <input
                id={fieldId}
                className="vc-input"
                type={field.type === 'url' && filter ? 'text' : field.type}
                step={field.type === 'number' ? 'any' : undefined}
                value={text}
                placeholder={field.placeholder}
                required={required}
                onChange={(event) => onChange(field, event.target.value)}
              />
            )}
          </div>
        );
      })}
    </div>
  );
}

interface KBMetadataEditorProps {
  fields: KBFieldSchema[];
  raw: string;
  onChange: (raw: string) => void;
}

export function KBMetadataEditor({ fields, raw, onChange }: KBMetadataEditorProps) {
  const [showJson, setShowJson] = React.useState(false);
  let metadata: Record<string, unknown> | undefined;
  try {
    metadata = readKBMetadata(raw);
  } catch {
    // Keep the original text editable while the JSON is incomplete.
  }
  return (
    <fieldset className="vc-kb-fieldset">
      <legend>结构化元数据</legend>
      {fields.length > 0 && (
        <button type="button" className="vc-btn vc-btn--ghost vc-btn--sm" onClick={() => setShowJson(!showJson)} disabled={!metadata}>
          {showJson ? '使用分类字段' : '编辑 JSON'}
        </button>
      )}
      {fields.length > 0 && metadata && !showJson ? (
        <KBAttributeFields
          fields={fields}
          value={metadata}
          onChange={(field, value) => {
            // MCP attribute filters compare JSON string values, including number inputs.
            const next = { ...metadata, [field.key]: value };
            if (value === '') delete next[field.key];
            onChange(JSON.stringify(next, null, 2));
          }}
        />
      ) : (
        <label className="vc-field">
          <span className="vc-field-label">元数据 JSON</span>
          <textarea className="vc-textarea vc-textarea--mono" value={raw} onChange={(event) => onChange(event.target.value)} />
        </label>
      )}
    </fieldset>
  );
}
