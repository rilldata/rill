<script lang="ts">
  import Button from "@rilldata/web-common/components/button/Button.svelte";
  import * as Dialog from "@rilldata/web-common/components/dialog";
  import Checkbox from "@rilldata/web-common/components/forms/Checkbox.svelte";
  import Input from "@rilldata/web-common/components/forms/Input.svelte";
  import InputLabel from "@rilldata/web-common/components/forms/InputLabel.svelte";
  import Select from "@rilldata/web-common/components/forms/Select.svelte";
  import Switch from "@rilldata/web-common/components/forms/Switch.svelte";
  import type { CanvasEntity } from "@rilldata/web-common/features/canvas/stores/canvas-entity";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { untrack } from "svelte";
  import type { YAMLPath } from "../../layout-util";
  import {
    controlToYAML,
    defaultControlName,
    filterBarTimeRanges,
    listLevelItems,
    takenOnLevel,
    TIME_GRAIN_OPTIONS,
    type ControlDraft,
    type ControlLevelRef,
    type EditableControlKind,
  } from "../control-edit";
  import {
    componentText,
    controlKindLabel,
    controlOptionLabel,
  } from "../control-labels";
  import { ControlKind, offeredTimeGrains } from "../controls";
  import DimensionValuesInput from "./DimensionValuesInput.svelte";
  import { controlLevelLabel } from "./labels";

  // The form for a filter or time control. It's open while mounted. Field pickers are set on
  // the field they pick, in the widget's inspector.
  let {
    canvas,
    levels,
    levelPath,
    initial = undefined,
    isNew,
    metricsViewName = undefined,
    onSave,
    onCancel,
  }: {
    canvas: CanvasEntity;
    // The levels the control can be declared on. With one level, the choice is hidden.
    levels: ControlLevelRef[];
    // The level the control is (or will be) declared on.
    levelPath: YAMLPath;
    initial?: ControlDraft;
    isNew: boolean;
    // Limits the dimensions on offer to one metrics view, e.g. a widget's.
    metricsViewName?: string;
    // `ignoring` are the widgets of the level that opt out of the control.
    onSave: (
      draft: ControlDraft,
      levelPath: YAMLPath,
      ignoring: YAMLPath[],
    ) => void;
    onCancel: () => void;
  } = $props();

  // The form starts from the props as they are when the dialog opens; later changes to them
  // (e.g. the document reconciling) must not reset what the builder typed.
  const seed = untrack(() => ({ initial, levels, levelPath }));

  // Time controls offer what the canvas's filter bar offers: its time ranges, and the grains its
  // metrics views offer.
  const timePresets = untrack(() => {
    const { yamlConfigProvider, metricsViewsProvider } =
      canvas.dashboardProvider;
    return {
      ranges: filterBarTimeRanges(
        yamlConfigProvider.timeRanges,
        metricsViewsProvider.largestMinTimeGrain,
        metricsViewsProvider.maxQueryTimeRange,
      ),
      grains: offeredTimeGrains(
        TIME_GRAIN_OPTIONS,
        metricsViewsProvider.availableTimeGrains,
      ),
    };
  });

  let kind = $state<EditableControlKind>(
    seed.initial?.kind ?? ControlKind.Filter,
  );
  let field = $state(seed.initial?.field ?? "");
  // A new time range control starts with a few common ranges, which show as buttons: every range
  // the filter bar offers would be a long menu. Without those, it starts with the first few.
  const COMMON_TIME_RANGES = ["7D", "30D", "3M", "12M"];
  // A new time grain control starts with the grains most charts switch between.
  const COMMON_TIME_GRAINS = ["day", "week", "month"];
  function startingTimeGrains(grains: string[]): string[] {
    const common = grains.filter((g) => COMMON_TIME_GRAINS.includes(g));
    return common.length > 1 ? common : grains;
  }

  function startingTimeRanges(ranges: string[]): string[] {
    const common = ranges.filter((r) => COMMON_TIME_RANGES.includes(r));
    return common.length > 1 ? common : ranges.slice(0, 4);
  }
  // The time ranges or grains on offer.
  let options = $state<string[]>(seed.initial?.options ?? []);
  // A filter's allowed values and default. Empty lets viewers pick any value, and start without a filter.
  let allowedValues = $state<string[]>(
    seed.initial?.kind === ControlKind.Filter ? seed.initial.options : [],
  );
  let defaultValues = $state<string[]>(
    seed.initial?.kind === ControlKind.Filter ? seed.initial.default : [],
  );
  let customRangesText = $state(
    seed.initial?.kind === ControlKind.TimeRange
      ? seed.initial.options
          .filter((o) => !timePresets.ranges.includes(o))
          .join(", ")
      : "",
  );
  let defaultValue = $state(
    seed.initial && seed.initial.kind !== ControlKind.Filter
      ? (seed.initial.default[0] ?? "")
      : "",
  );
  let multiple = $state(seed.initial?.multiple ?? false);
  // Whether the default values are excluded instead of included.
  let exclude = $state(seed.initial?.exclude ?? false);
  let label = $state(seed.initial?.label ?? "");
  let levelIndex = $state(
    String(
      Math.max(
        0,
        seed.levels.findIndex(
          (l) => l.path.join("/") === seed.levelPath.join("/"),
        ),
      ),
    ),
  );

  let metricsViews = $derived(canvas._metricsViews);
  let parsedContent = $derived(canvas.parsedContent);

  let isFilter = $derived(kind === ControlKind.Filter);
  // The filter bar's `single_select` keeps a dimension's filter to one value, and its controls too.
  let singleSelect = $derived(
    isFilter &&
      !!field &&
      canvas.dashboardProvider.yamlConfigProvider.isSingleSelectFilter(field),
  );
  let level = $derived(levels[Number(levelIndex)] ?? levels[0]);
  // Only a control that holds several values offers to exclude them.
  let holdsSeveral = $derived(isFilter && multiple && !singleSelect);
  // A control that excludes its defaults but now holds one value, e.g. because its dimension became
  // single-select. Saving it as it stands would include the values it excluded, which shows the
  // opposite, so it waits until the builder clears the default or picks the value to include.
  // The runtime rejects such a control too, see `ValidateControls`.
  let excludesOneValue = $derived(
    isFilter && !holdsSeveral && exclude && defaultValues.length > 0,
  );

  // Dimensions of the metrics views in play, by name.
  let dimensions = $derived.by(() => {
    const res = new Map<string, string>();
    const views = metricsViewName
      ? [$metricsViews[metricsViewName]]
      : Object.values($metricsViews);
    for (const view of views) {
      for (const d of view?.state?.validSpec?.dimensions ?? []) {
        if (d.name && !res.has(d.name))
          res.set(d.name, d.displayName || d.name);
      }
    }
    // Keep the dimension the control already names, even if no metrics view has it now.
    if (field && !res.has(field)) res.set(field, field);
    return res;
  });

  function splitList(text: string): string[] {
    return [
      ...new Set(
        text
          .split(",")
          .map((v) => v.trim())
          .filter(Boolean),
      ),
    ];
  }

  let presets = $derived(
    kind === ControlKind.TimeRange ? timePresets.ranges : timePresets.grains,
  );
  // The options as they'd be written, per kind.
  let resolvedOptions = $derived.by(() => {
    if (isFilter) return allowedValues;
    return [
      ...presets.filter((o) => options.includes(o)),
      ...(kind === ControlKind.TimeRange ? splitList(customRangesText) : []),
    ];
  });

  // The name the control has or will have, which items' `ignore_controls` refer to.
  const emptyDraft = {
    options: [],
    default: [],
    multiple: false,
    exclude: false,
    label: "",
  };
  let controlName = $derived(
    defaultControlName(
      controlToYAML({
        ...emptyDraft,
        kind,
        field,
        name: seed.initial?.name ?? "",
      }),
    ),
  );
  // The name of the control being edited, which stays free for it on its level.
  const seedName = seed.initial
    ? defaultControlName(controlToYAML(seed.initial))
    : "";

  // The metrics views that have the filter's dimension, whose values the pickers offer.
  let valueViews = $derived(
    (metricsViewName ? [metricsViewName] : Object.keys($metricsViews)).filter(
      (name) =>
        $metricsViews[name]?.state?.validSpec?.dimensions?.some(
          (d) => d.name === field,
        ),
    ),
  );
  let { timeStart, timeEnd } = $derived(canvas.timeFilterManager);

  // The widgets the control can change at the chosen level: a filter needs its dimension in the
  // widget's metrics view, and a time control a time dimension there. The designer sees which
  // ones follow it, and can take a widget of a container or tab out of it.
  let widgets = $derived(
    !isFilter || field
      ? listLevelItems(
          $parsedContent,
          level.path,
          kind,
          field,
          controlName,
          (spec) => {
            const view =
              typeof spec.metrics_view === "string"
                ? $metricsViews[spec.metrics_view]?.state?.validSpec
                : undefined;
            return isFilter
              ? !!view?.dimensions?.some((d) => d.name === field)
              : !!view?.timeDimension;
          },
        )
      : null,
  );
  // The widgets whose box the designer ticked or cleared, by YAML path.
  let followChoices = $state<Record<string, boolean>>({});
  function follows(widget: { path: YAMLPath; follows: boolean }): boolean {
    return followChoices[widget.path.join("/")] ?? widget.follows;
  }
  let affected = $derived(
    widgets?.filter((w) => !w.hasOwn && follows(w)).length ?? null,
  );

  // Titles as viewers read them: a `{control_name}` in one shows what that control is set to.
  let components = $derived(canvas.componentsStore);
  let componentsByPath = $derived(
    new Map(
      [...$components.values()].map((c) => [
        c.pathInYAML.slice(0, -1).join("/"),
        c,
      ]),
    ),
  );
  function widgetTitle(widget: { path: YAMLPath; title: string }): string {
    const component = componentsByPath.get(widget.path.join("/"));
    return (
      (component && componentText(component, widget.title)) || widget.title
    );
  }

  // A level takes one control per thing it changes, so the form offers no kind, dimension or
  // level that would make a second one there, rather than reporting the conflict. The level
  // comes first in the form, since the choices after it depend on it.
  function takenAt(path: YAMLPath) {
    return takenOnLevel(
      $parsedContent,
      path,
      !isNew && path.join("/") === seed.levelPath.join("/") ? seedName : "",
    );
  }
  let takenHere = $derived(takenAt(level.path));
  let kindOptions = $derived(
    [ControlKind.Filter, ControlKind.TimeRange, ControlKind.TimeGrain]
      .filter(
        (k) => k === kind || k === ControlKind.Filter || !takenHere(k, ""),
      )
      .map((value) => ({ value, label: controlKindLabel(value) })),
  );
  let dimensionOptions = $derived(
    [...dimensions]
      .filter(([name]) => name === field || !takenHere(kind, name))
      .map(([value, label]) => ({ value, label })),
  );
  let levelOptions = $derived(
    levels.flatMap((l, i) =>
      String(i) === levelIndex ||
      (isFilter && !field) ||
      !takenAt(l.path)(kind, field)
        ? [{ value: String(i), label: controlLevelLabel(l) }]
        : [],
    ),
  );
  // Another control on the level that changes the same thing. Only the first of two applies,
  // so the runtime rejects the second. The choices on offer avoid it; this catches the rest, such
  // as the canvas changing while the dialog is open.
  let levelConflict = $derived(
    !isFilter || field ? takenHere(kind, field) : "",
  );

  let optionsError = $derived(
    !isFilter && resolvedOptions.length < 1
      ? m.canvas_control_dialog_need_option()
      : "",
  );
  let valid = $derived(
    (!isFilter || !!field) &&
      !optionsError &&
      !levelConflict &&
      !excludesOneValue,
  );

  function setKind(next: string) {
    kind = next as EditableControlKind;
    // A dimension or the options of one kind mean nothing to another.
    setField("");
    defaultValue = "";
    options =
      kind === ControlKind.TimeRange
        ? startingTimeRanges(timePresets.ranges)
        : kind === ControlKind.TimeGrain
          ? startingTimeGrains(timePresets.grains)
          : [];
  }

  function setField(next: string) {
    field = next;
    // Values of one dimension mean nothing to another.
    allowedValues = [];
    defaultValues = [];
  }

  function setAllowedValues(next: string[]) {
    allowedValues = next;
    if (next.length) {
      defaultValues = defaultValues.filter((v) => next.includes(v));
    }
  }

  function toggleOption(value: string, checked: boolean) {
    options = checked
      ? [...options, value]
      : options.filter((o) => o !== value);
    if (!checked && defaultValue === value) defaultValue = "";
  }

  function save() {
    if (!valid) return;
    onSave(
      {
        kind,
        field: isFilter ? field : "",
        options: resolvedOptions,
        default: isFilter
          ? holdsSeveral
            ? defaultValues
            : defaultValues.slice(0, 1)
          : defaultValue
            ? [defaultValue]
            : [],
        multiple: holdsSeveral,
        exclude: holdsSeveral && exclude && defaultValues.length > 0,
        label: label.trim(),
        name: seed.initial?.name ?? "",
      },
      level.path,
      (widgets ?? []).filter((w) => !follows(w)).map((w) => w.path),
    );
  }
</script>

<Dialog.Root
  open
  onOpenChange={(open) => {
    if (!open) onCancel();
  }}
>
  <Dialog.Content class="max-w-lg" aria-label={m.canvas_viewer_controls()}>
    <Dialog.Header>
      <Dialog.Title>
        {isNew
          ? m.canvas_control_dialog_add_title()
          : m.canvas_control_dialog_edit_title()}
      </Dialog.Title>
    </Dialog.Header>

    <div class="form">
      {#if levels.length > 1}
        <Select
          id="canvas-control-level"
          label={m.canvas_control_dialog_applies_to()}
          tooltip={m.canvas_control_dialog_applies_to_hint()}
          size="md"
          sameWidth
          full
          value={levelIndex}
          options={levelOptions}
          onChange={(value) => {
            levelIndex = value;
            followChoices = {};
          }}
        />
      {/if}

      <Select
        id="canvas-control-kind"
        label={m.canvas_control_dialog_kind()}
        size="md"
        sameWidth
        full
        value={kind}
        options={kindOptions}
        onChange={setKind}
      />

      {#if isFilter}
        <Select
          id="canvas-control-field"
          label={m.canvas_control_dialog_field_filter()}
          size="md"
          sameWidth
          full
          enableSearch
          value={field}
          options={dimensionOptions}
          onChange={setField}
        />
      {/if}

      {#if isFilter}
        <div class="flex flex-col gap-y-1">
          <div class="flex items-center gap-x-2">
            <Switch
              id="canvas-control-multiple"
              small
              checked={multiple && !singleSelect}
              disabled={singleSelect}
              onCheckedChange={(checked) => (multiple = checked)}
            />
            <label for="canvas-control-multiple" class="text-sm">
              {m.canvas_control_dialog_multiple()}
            </label>
          </div>
          {#if singleSelect}
            <span class="text-xs text-fg-secondary">
              {m.canvas_control_dialog_multiple_single_select()}
            </span>
          {/if}
        </div>
        <DimensionValuesInput
          id="canvas-control-values"
          label={m.canvas_control_dialog_allowed_values()}
          hint={m.canvas_control_dialog_allowed_values_hint()}
          placeholder={m.canvas_control_dialog_allowed_values_any()}
          values={allowedValues}
          dimension={field}
          metricsViewNames={valueViews}
          {timeStart}
          {timeEnd}
          onChange={setAllowedValues}
        />
        <DimensionValuesInput
          id="canvas-control-default-values"
          label={m.canvas_control_dialog_default()}
          hint={m.canvas_control_dialog_default_filter_hint()}
          placeholder={m.canvas_control_dialog_default_none()}
          values={holdsSeveral ? defaultValues : defaultValues.slice(0, 1)}
          multiple={holdsSeveral}
          dimension={field}
          metricsViewNames={valueViews}
          choices={allowedValues}
          {timeStart}
          {timeEnd}
          onChange={(values) => {
            defaultValues = values;
            // A control that holds one value includes the value picked, as the filter bar's
            // single-select filter does.
            if (!holdsSeveral) exclude = false;
          }}
        />
        {#if excludesOneValue}
          <!-- Saving waits for this, so it reads as an error. -->
          <span class="text-xs text-destructive" role="alert">
            {m.canvas_control_dialog_exclude_one_value()}
          </span>
        {/if}
        {#if holdsSeveral && defaultValues.length}
          <div class="flex items-center gap-x-2">
            <Switch
              id="canvas-control-exclude"
              small
              checked={exclude}
              onCheckedChange={(checked) => (exclude = checked)}
            />
            <label for="canvas-control-exclude" class="text-sm">
              {m.canvas_control_dialog_exclude()}
            </label>
          </div>
        {/if}
      {:else}
        <div class="flex flex-col gap-y-1">
          <InputLabel
            id="canvas-control-options"
            capitalize={false}
            label={kind === ControlKind.TimeRange
              ? m.canvas_control_dialog_options_time_range()
              : m.canvas_control_dialog_options_time_grain()}
          />
          <div
            class="checklist"
            role="group"
            aria-label={m.canvas_control_dialog_options()}
          >
            {#each presets as option (option)}
              <Checkbox
                id="canvas-control-option-{option}"
                label={controlOptionLabel({ kind }, option, (name) => name)}
                labelClass="text-xs"
                checked={options.includes(option)}
                onCheckedChange={(checked) =>
                  toggleOption(option, checked === true)}
              />
            {/each}
          </div>
          {#if optionsError}
            <!-- Saving waits for this, so it reads as an error. -->
            <span class="text-xs text-destructive" role="alert">
              {optionsError}
            </span>
          {/if}
        </div>

        {#if kind === ControlKind.TimeRange}
          <Input
            id="canvas-control-custom-ranges"
            capitalizeLabel={false}
            size="md"
            label={m.canvas_control_dialog_custom_ranges()}
            hint={m.canvas_control_dialog_custom_ranges_hint()}
            optional
            bind:value={customRangesText}
          />
        {/if}

        <Select
          id="canvas-control-default"
          label={m.canvas_control_dialog_default()}
          size="md"
          sameWidth
          full
          value={resolvedOptions.includes(defaultValue) ? defaultValue : ""}
          placeholder={m.canvas_inherit_from_canvas()}
          clearable
          options={resolvedOptions.map((value) => ({
            value,
            label: controlOptionLabel({ kind }, value, (name) => name),
          }))}
          onChange={(value) => (defaultValue = value)}
        />
      {/if}

      {#if levelConflict}
        <p class="text-xs text-destructive" role="alert">
          {m.canvas_control_dialog_level_conflict({
            level: controlLevelLabel(level),
            name: levelConflict,
          })}
        </p>
      {:else if widgets && affected !== null}
        <div class="flex flex-col gap-y-1">
          <span class="text-xs" class:text-fg-secondary={affected > 0}>
            {widgets.length > 0
              ? m.canvas_control_dialog_affects({ count: affected })
              : isFilter
                ? m.canvas_control_dialog_affects_none_filter()
                : m.canvas_control_dialog_affects_none_time()}
          </span>
          {#if widgets.length}
            <div
              class="checklist"
              role="group"
              aria-label={m.canvas_control_dialog_widgets()}
            >
              {#each widgets as widget (widget.path.join("/"))}
                {@const title = widgetTitle(widget)}
                {#if level.kind === "item"}
                  <span class="text-xs">{title}</span>
                {:else if widget.hasOwn}
                  <span class="text-xs text-fg-secondary">
                    {m.canvas_control_dialog_widget_own({ title })}
                  </span>
                {:else}
                  <Checkbox
                    id="canvas-control-widget-{widget.path.join('-')}"
                    label={title}
                    labelClass="text-xs"
                    checked={follows(widget)}
                    onCheckedChange={(checked) =>
                      (followChoices[widget.path.join("/")] = checked === true)}
                  />
                {/if}
              {/each}
            </div>
          {/if}
        </div>
      {/if}

      <Input
        id="canvas-control-label"
        capitalizeLabel={false}
        size="md"
        label={m.canvas_control_dialog_label()}
        optional
        bind:value={label}
      />
    </div>

    <Dialog.Footer>
      <Button type="secondary" onClick={onCancel}>{m.common_cancel()}</Button>
      <Button type="primary" disabled={!valid} onClick={save}>
        {isNew
          ? m.canvas_viewer_controls_add()
          : m.canvas_control_dialog_save()}
      </Button>
    </Dialog.Footer>
  </Dialog.Content>
</Dialog.Root>

<style lang="postcss">
  .form {
    @apply flex flex-col gap-y-3 max-h-[65vh] overflow-y-auto px-0.5 py-1;
  }

  .checklist {
    @apply flex flex-col gap-y-1.5 max-h-40 overflow-y-auto;
    @apply rounded-sm border p-2;
  }
</style>
