<script lang="ts" context="module">
  import type { V1AlertSpec } from "@rilldata/web-common/runtime-client";

  export type CreateAlertProps = {
    mode: "create";
    exploreName: string;
  };

  export type EditAlertProps = {
    mode: "edit";
    alertSpec: V1AlertSpec;
  };
</script>

<script lang="ts">
  import { page } from "$app/stores";
  import { getAlertDashboardName } from "@rilldata/web-admin/features/alerts/selectors.ts";
  import { DialogTitle } from "@rilldata/web-common/components/dialog";
  import * as DialogTabs from "@rilldata/web-common/components/dialog/tabs";
  import {
    AIConditionType,
    generateAIAlertName,
    getAIAlertResolverProps,
    getAlertAggregationRequest,
  } from "@rilldata/web-common/features/alerts/ai-alert-utils.ts";
  import { getNewAlertInitialFormValues } from "@rilldata/web-common/features/alerts/create-alert-utils.ts";
  import AlertDialogCriteriaTab from "@rilldata/web-common/features/alerts/criteria-tab/AlertDialogCriteriaTab.svelte";
  import AlertDialogDataTab from "@rilldata/web-common/features/alerts/data-tab/AlertDialogDataTab.svelte";
  import AlertDialogDeliveryTab from "@rilldata/web-common/features/alerts/delivery-tab/AlertDialogDeliveryTab.svelte";
  import {
    alertFormValidationSchema,
    type AlertFormValues,
    checkIsTabValid,
    FieldsByTab,
    getAlertQueryArgsFromFormValues,
    getNotifyRowsLimitFromFormValues,
  } from "@rilldata/web-common/features/alerts/form-utils.ts";
  import {
    generateAlertName,
    isSomeFieldTainted,
  } from "@rilldata/web-common/features/alerts/utils.ts";
  import {
    ResourceKind,
    useFilteredResources,
  } from "@rilldata/web-common/features/entity-management/resource-selectors.ts";
  import { templateToSave } from "@rilldata/web-common/features/notification-templates/template-options";
  import { useExploreValidSpec } from "@rilldata/web-common/features/explores/selectors.ts";
  import { convertFormValuesToCronExpression } from "@rilldata/web-common/features/scheduled-reports/time-utils.ts";
  import {
    createReportFilterManagers,
    getFilterParamsFromAggregationRequest,
  } from "@rilldata/web-common/features/scheduled-reports/utils.ts";
  import { ExploreDashboardConfigProvider } from "@rilldata/web-common/features/dashboards/providers/DashboardConfigProvider.svelte.ts";
  import { get } from "svelte/store";
  import { eventBus } from "@rilldata/web-common/lib/event-bus/event-bus.ts";
  import { queryClient } from "@rilldata/web-common/lib/svelte-query/globalQueryClient.ts";
  import {
    getRuntimeServiceGetResourceQueryKey,
    getRuntimeServiceListResourcesQueryKey,
  } from "@rilldata/web-common/runtime-client";
  import { useRuntimeClient } from "@rilldata/web-common/runtime-client/v2";
  import { m } from "@rilldata/web-common/lib/i18n/gen/messages";
  import { X } from "lucide-svelte";
  import { defaults, superForm } from "sveltekit-superforms";
  import Button from "web-common/src/components/button/Button.svelte";
  import { onDestroy } from "svelte";
  import type { AlertFormMetadataProvider } from "@rilldata/web-common/features/alerts/AlertFormMetadataProvider.ts";
  import { EmbedStore } from "@rilldata/web-common/features/embeds/embed-store.ts";
  import { augmentUrlParams } from "@rilldata/web-common/features/dashboards/url-state/augment-url-params.ts";

  export let onClose: () => void;
  export let onCancel: () => void;
  export let props: CreateAlertProps | EditAlertProps;
  export let provider: AlertFormMetadataProvider;
  export let initialValues: ReturnType<typeof getNewAlertInitialFormValues>;
  // True if the form shows the field for the email of the embed user who created the alert (see AlertFormDataWrapper).
  export let showEmbedOwnerEmail: boolean;

  const isEmbedded = EmbedStore.isEmbedded();
  // Alerts created from an embed run as the creator, can't be sent to Slack and can't use an AI condition,
  // including when an admin edits one outside of the embed.
  const isCreatedFromEmbed =
    isEmbedded ||
    (props.mode === "edit" &&
      !!props.alertSpec.annotations?.admin_embed_owner_id);

  const runtimeClient = useRuntimeClient();
  const templatesQuery = useFilteredResources(
    runtimeClient,
    ResourceKind.NotificationTemplate,
  );

  $: ({ alert: alertName } = $page.params);
  $: ({ instanceId } = runtimeClient);

  // Convenience variable to be used when other fields from props are not needed.
  // Typescript won't parse the object switch if this is used in conditionals, so some statements below don't use this.
  const isCreateForm = props.mode === "create";

  const exploreName =
    props.mode === "create"
      ? props.exploreName
      : getAlertDashboardName(props.alertSpec);

  $: validExploreSpec = useExploreValidSpec(runtimeClient, exploreName);
  $: metricsViewSpec = $validExploreSpec.data?.metricsView ?? {};

  const { mutation } = provider;

  // The explore's provider resolves its metrics view and yaml config,
  // so the filter form follows the explore's settings, such as `lock_time_zone`.
  const dashboardConfigProvider = new ExploreDashboardConfigProvider(
    runtimeClient,
    exploreName,
  );
  const { expressionFilterManager, timeFilterManager, cleanup } =
    createReportFilterManagers(
      runtimeClient,
      dashboardConfigProvider,
      // Explore urls carry the singular `f` param.
      true,
      props.mode === "create"
        ? get(page).url.searchParams
        : getFilterParamsFromAggregationRequest(
            getAlertAggregationRequest(
              props.alertSpec,
              initialValues.metricsViewName,
            ),
          ),
    );

  const superFormInstance = superForm(
    defaults(initialValues, alertFormValidationSchema),
    {
      SPA: true,
      validators: alertFormValidationSchema,
      dataType: "json",
      async onUpdate({ form }) {
        if (!form.valid) return;
        const values = form.data;
        return handleSubmit(values);
      },
      validationMethod: "oninput",
      invalidateAll: false,
    },
  );
  const { form, errors, enhance, submit, submitting, tainted, validate } =
    superFormInstance;

  const formId = isCreateForm ? "create-alert-form" : "edit-alert-form";
  $: dialogTitle = isCreateForm
    ? m.alert_form_create_title()
    : m.alert_form_edit_title();

  $: tabs = [
    m.alert_form_tab_data(),
    m.alert_form_tab_criteria(),
    m.alert_form_tab_delivery(),
  ];

  /**
   * Because this form's fields are spread over multiple tabs, we implement our own `isValid` logic for each tab.
   * A tab is valid (i.e. it's okay to proceed to the next tab) if:
   * 1) The tab's required fields are filled out
   * 2) The tab's fields don't have errors.
   */
  $: isTabValid = checkIsTabValid(currentTabIndex, $form, $errors);

  let currentTabIndex = 0;

  async function handleSubmit(values: AlertFormValues) {
    const refreshCron = convertFormValuesToCronExpression(
      values.frequency,
      values.dayOfWeek,
      values.timeOfDay,
      values.dayOfMonth,
    );

    const isAIAlert = values.conditionType === AIConditionType;
    // Keyed by the metrics view's resource name, which can differ in casing from the explore's reference.
    const where =
      expressionFilterManager.topLevelJoiner.expr[
        expressionFilterManager.metricsViewsProvider.metricsViewNames[0]
      ];

    await $mutation.mutateAsync({
      org: provider.organization,
      project: provider.project,
      name: alertName,
      data: {
        options: {
          displayName: values.name,
          ...(isAIAlert
            ? {
                resolver: "ai",
                resolverProperties: getAIAlertResolverProps(
                  values,
                  where,
                  timeFilterManager,
                ),
              }
            : {
                queryName: "MetricsViewAggregation",
                queryArgsJson: JSON.stringify(
                  getAlertQueryArgsFromFormValues(
                    values,
                    where,
                    timeFilterManager,
                  ),
                ),
              }),
          metricsViewName: values.metricsViewName,
          notifyRowsLimit: getNotifyRowsLimitFromFormValues(values),
          slackChannels: values.enableSlackNotification
            ? values.slackChannels.filter(Boolean)
            : undefined,
          slackUsers: values.enableSlackNotification
            ? values.slackUsers.filter(Boolean)
            : undefined,
          emailRecipients: values.enableEmailNotification
            ? values.emailRecipients.filter(Boolean)
            : undefined,
          // Only sent if the field is shown, since the creator can't unsubscribe once their email is saved.
          // The admin service ignores it unless the creator edits the alert, so other editors keep the saved email.
          embedOwnerEmail:
            isEmbedded && showEmbedOwnerEmail
              ? values.embedOwnerEmail.trim()
              : undefined,
          notificationTemplate:
            templateToSave(
              $templatesQuery.data ?? [],
              "alert",
              values.notificationTemplate,
            ) || undefined,
          notificationMessage: values.notificationMessage || undefined,
          // Attachments are only sent with emails, and the export options only apply to attachments.
          // An AI alert has no rows to attach.
          ...(values.enableEmailNotification &&
          values.exportAttach &&
          !isAIAlert
            ? {
                exportAttach: true,
                exportFormat: values.exportFormat,
                exportLimit: values.exportLimit || undefined,
                exportIncludeHeader: values.exportIncludeHeader,
              }
            : { exportAttach: false }),
          // An AI alert is always checked on a schedule (see AlertDialogDeliveryTab).
          refreshCron:
            isAIAlert || !values.refreshWhenDataRefreshes ? refreshCron : "", // for testing: "* * * * *"
          refreshTimeZone: values.timeZone,
          renotify: !!values.snooze,
          renotifyAfterSeconds: values.snooze ? Number(values.snooze) : 0,
          webOpenPath: `/explore/${encodeURIComponent(exploreName)}`,
          webOpenState: augmentUrlParams(
            "explore",
            // An edited alert keeps its own state, never the current page's url.
            props.mode === "edit"
              ? (props.alertSpec?.annotations ?? {})
              : undefined,
            expressionFilterManager,
            timeFilterManager,
          ),
        },
      },
    });
    if (!isCreateForm) {
      void queryClient.invalidateQueries({
        queryKey: getRuntimeServiceGetResourceQueryKey(instanceId, {
          name: {
            name: alertName,
            kind: ResourceKind.Alert,
          },
        }),
      });
    }
    await queryClient.invalidateQueries({
      queryKey: getRuntimeServiceListResourcesQueryKey(instanceId),
    });
    onClose();
    if (isCreateForm) {
      // In an embed, the alerts page is only reachable when navigation is enabled.
      const showAlertsLink =
        !isEmbedded || !!EmbedStore.getInstance()?.navigationEnabled;
      eventBus.emit("notification", {
        message: m.alert_form_created(),
        link: showAlertsLink
          ? {
              href: `${provider.pageBasePath}/alerts`,
              text: m.alert_form_go_to_alerts(),
            }
          : undefined,
      });
    } else {
      eventBus.emit("notification", {
        message: m.alert_form_edited(),
        type: "success",
      });
    }
  }

  $: measure = $form.measure;
  function measureUpdated(mes: string) {
    $form.criteria.forEach((c) => (c.measure = mes));
    $form.criteria = [...$form.criteria];
  }
  $: measureUpdated(measure);

  function handleCancel() {
    if ($tainted && isSomeFieldTainted($tainted)) {
      onCancel();
    } else {
      onClose();
    }
  }

  function handleBack() {
    currentTabIndex -= 1;
  }

  function handleNextTab() {
    if (!isTabValid) {
      FieldsByTab[currentTabIndex]?.forEach((field) => validate(field as any));
      return;
    }
    currentTabIndex += 1;

    if (!isCreateForm || currentTabIndex !== 2 || $tainted?.name) {
      return;
    }
    // if the user came to the delivery tab and name was not changed then auto generate it
    const name =
      $form.conditionType === AIConditionType
        ? generateAIAlertName($form.aiCondition)
        : generateAlertName(
            $form,
            timeFilterManager.showComparison
              ? timeFilterManager.comparisonTimeRange
              : undefined,
            metricsViewSpec,
          );
    if (!name) return;
    $form.name = name;
  }

  onDestroy(cleanup);
</script>

<!-- Cap the form to the viewport so the dialog never overflows a small window.
     The tab body keeps a 600px height on large screens but shrinks and scrolls when space is tight. -->
<form
  autocomplete="off"
  class="flex flex-col gap-y-3 max-h-[calc(100dvh-2rem)]"
  id={formId}
  onsubmit={(e) => {
    e.preventDefault();
    submit(e);
  }}
  use:enhance
>
  <DialogTitle
    class="px-6 py-4 text-fg-primary text-lg font-semibold leading-7 flex flex-row items-center justify-between"
  >
    <div>{dialogTitle}</div>
    <Button type="link" noStroke compact onClick={handleCancel}>
      <X strokeWidth={3} size={16} class="text-fg-secondary" />
    </Button>
  </DialogTitle>
  <DialogTabs.Root value={tabs[currentTabIndex]} class="flex flex-col min-h-0">
    <DialogTabs.List class="border-t flex w-full">
      {#each tabs as tab, i (i)}
        <DialogTabs.Trigger value={tab} tabIndex={i} class="flex-1 w-auto">
          {tab}
        </DialogTabs.Trigger>
      {/each}
    </DialogTabs.List>
    <div class="p-3 bg-surface-subtle h-[600px] min-h-0 shrink overflow-auto">
      <DialogTabs.Content {currentTabIndex} tabIndex={0} value={tabs[0]}>
        <AlertDialogDataTab
          {superFormInstance}
          {expressionFilterManager}
          {timeFilterManager}
          {dashboardConfigProvider}
          aiConditionAllowed={!isCreatedFromEmbed}
        />
      </DialogTabs.Content>
      <DialogTabs.Content {currentTabIndex} tabIndex={1} value={tabs[1]}>
        <AlertDialogCriteriaTab
          {superFormInstance}
          {expressionFilterManager}
          {timeFilterManager}
        />
      </DialogTabs.Content>
      <DialogTabs.Content {currentTabIndex} tabIndex={2} value={tabs[2]}>
        <AlertDialogDeliveryTab
          {superFormInstance}
          {exploreName}
          {provider}
          {showEmbedOwnerEmail}
          slackAllowed={!isCreatedFromEmbed}
        />
      </DialogTabs.Content>
    </div>
  </DialogTabs.Root>
  <div class="px-6 py-3 flex items-center gap-x-2">
    <div class="grow"></div>
    {#if currentTabIndex === 0}
      <Button onClick={handleCancel} type="secondary">
        {m.alert_form_cancel()}
      </Button>
    {:else}
      <Button onClick={handleBack} type="secondary">
        {m.alert_form_back()}
      </Button>
    {/if}
    {#if currentTabIndex !== 2}
      <Button type="primary" onClick={handleNextTab}>
        {m.alert_form_next()}
      </Button>
    {:else}
      <Button type="primary" disabled={$submitting} form={formId} submitForm>
        {isCreateForm ? m.alert_form_create() : m.alert_form_update()}
      </Button>
    {/if}
  </div>
</form>
