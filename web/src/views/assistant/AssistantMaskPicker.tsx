// 懒加载的新建助手对话人格面具选择器：仅在 /persona/new 场景加载，对首屏 FIRST_SCREEN_BUDGET 零增量。
import { useEffect, useState } from "react";
import { t } from "../../i18n";
import { listAgentMasks, maskColorClasses, maskIconName, type AgentMask } from "../../lib/agent-masks";
import { isAbort } from "../../lib/api";
import { cx } from "../../ui/atoms";
import { Icon } from "../../ui/icons";

export interface AssistantMaskPickerProps {
  manager?: string;
  value: string;
  disabled?: boolean;
  onChange: (maskId: string) => void;
}

export default function AssistantMaskPicker({ manager, value, disabled, onChange }: AssistantMaskPickerProps) {
  const [masks, setMasks] = useState<AgentMask[]>([]);

  useEffect(() => {
    const controller = new AbortController();
    listAgentMasks({ manager, signal: controller.signal })
      .then((list) => {
        if (!controller.signal.aborted) setMasks(list);
      })
      .catch((err) => {
        if (!controller.signal.aborted && !isAbort(err)) setMasks([]);
      });
    return () => controller.abort();
  }, [manager]);

  if (masks.length === 0) return null;

  const selected = masks.find((m) => m.id === value) ?? null;

  return (
    <div className="mb-2.5 flex flex-col gap-1.5" data-testid="assistant-new-mask-picker">
      <div className="flex items-center justify-between gap-2 px-0.5">
        <span className="text-[11.5px] font-medium text-ink-3">{t("agent-masks.assistant_picker_label")}</span>
        {selected ? (
          <button
            type="button"
            disabled={disabled}
            onClick={() => onChange("")}
            className="text-[11.5px] text-ink-3 transition-colors hover:text-ink disabled:opacity-50"
          >
            {t("agent-masks.clear_mask")}
          </button>
        ) : (
          <span className="text-[11px] text-ink-3">{t("agent-masks.assistant_picker_hint")}</span>
        )}
      </div>
      <div className="flex flex-wrap gap-1.5" role="group" aria-label={t("agent-masks.assistant_picker_label")}>
        {masks.map((mask) => {
          const active = mask.id === value;
          const colors = maskColorClasses(mask.color);
          return (
            <button
              key={mask.id}
              type="button"
              disabled={disabled}
              aria-pressed={active}
              title={mask.description || mask.name}
              data-testid={`assistant-mask-option-${mask.id}`}
              onClick={() => onChange(active ? "" : mask.id)}
              className={cx(
                "inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 text-[12px] font-medium transition-colors disabled:opacity-50",
                active
                  ? cx(colors.badge, colors.border)
                  : "bg-surface text-ink-2 shadow-hairline hover:bg-hover hover:text-ink",
              )}
            >
              <Icon name={maskIconName(mask.icon)} size={12} />
              <span className="max-w-[160px] truncate">{mask.name}</span>
            </button>
          );
        })}
      </div>
    </div>
  );
}
