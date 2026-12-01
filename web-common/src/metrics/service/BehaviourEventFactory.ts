import type { GithubEventFields } from "@rilldata/web-common/metrics/service/GithubEventTypes";
import {
  type AddDataBehaviourEventFields,
  type BehaviourEvent,
  BehaviourEventAction,
  BehaviourEventMedium,
} from "./BehaviourEventTypes";
import { MetricsEventFactory } from "./MetricsEventFactory";
import {
  type CommonFields,
  type CommonUserFields,
  MetricsEventScreenName,
  MetricsEventSpace,
} from "./MetricsTypes";
import type { SourceConnectionType, SourceFileType } from "./SourceEventTypes";

export class BehaviourEventFactory extends MetricsEventFactory {
  public pageViewEvent(
    commonFields: CommonFields,
    commonUserFields: CommonUserFields,
    screen_name: MetricsEventScreenName,
    resource_type: string,
    resource_name: string,
  ): BehaviourEvent {
    const event = this.getBaseMetricsEvent(
      "behavioral",
      BehaviourEventAction.PageView,
      commonFields,
      commonUserFields,
    ) as BehaviourEvent;
    event.action = BehaviourEventAction.PageView;
    event.screen_name = screen_name;
    event.resource_type = resource_type;
    event.resource_name = resource_name;
    return event;
  }

  public navigationEvent(
    commonFields: CommonFields,
    commonUserFields: CommonUserFields,
    entity_id: string,
    medium: BehaviourEventMedium,
    space: MetricsEventSpace,
    source_screen: MetricsEventScreenName,
    screen_name: MetricsEventScreenName,
  ): BehaviourEvent {
    const event = this.getBaseMetricsEvent(
      "behavioral",
      BehaviourEventAction.Navigate,
      commonFields,
      commonUserFields,
    ) as BehaviourEvent;
    event.action = BehaviourEventAction.Navigate;
    event.entity_id = entity_id;
    event.medium = medium;
    event.space = space;
    event.screen_name = screen_name;
    event.source_screen = source_screen;
    return event;
  }

  public splashEvent(
    commonFields: CommonFields,
    commonUserFields: CommonUserFields,
    action: BehaviourEventAction,
    medium: BehaviourEventMedium,
    space: MetricsEventSpace,
    project_id: string,
  ): BehaviourEvent {
    const event = this.getBaseMetricsEvent(
      "behavioral",
      action,
      commonFields,
      commonUserFields,
    ) as BehaviourEvent;
    event.action = action;
    event.entity_id = project_id;
    event.medium = medium;
    event.space = space;
    event.screen_name = MetricsEventScreenName.Splash;
    return event;
  }

  public sourceSuccess(
    commonFields: CommonFields,
    commonUserFields: CommonUserFields,
    medium: BehaviourEventMedium,
    screen_name: MetricsEventScreenName,
    space: MetricsEventSpace,
    connection_type: SourceConnectionType,
    file_type: SourceFileType,
    glob: boolean,
  ): BehaviourEvent {
    const event = this.getBaseMetricsEvent(
      "behavioral",
      BehaviourEventAction.SourceSuccess,
      commonFields,
      commonUserFields,
    ) as BehaviourEvent;
    event.action = BehaviourEventAction.SourceSuccess;
    event.medium = medium;
    event.screen_name = screen_name;
    event.space = space;
    event.connection_type = connection_type;
    event.file_type = file_type;
    event.glob = glob;
    return event;
  }

  public sourceTrigger(
    commonFields: CommonFields,
    commonUserFields: CommonUserFields,
    action: BehaviourEventAction,
    medium: BehaviourEventMedium,
    screen_name: MetricsEventScreenName,
    space: MetricsEventSpace,
  ): BehaviourEvent {
    const event = this.getBaseMetricsEvent(
      "behavioral",
      action,
      commonFields,
      commonUserFields,
    ) as BehaviourEvent;
    event.action = action;
    event.medium = medium;
    event.screen_name = screen_name;
    event.space = space;
    return event;
  }

  public deployEvent(
    commonFields: CommonFields,
    commonUserFields: CommonUserFields,
    action: BehaviourEventAction,
  ): BehaviourEvent {
    const event = this.getBaseMetricsEvent(
      "behavioral",
      action,
      commonFields,
      commonUserFields,
    ) as BehaviourEvent;
    event.action = BehaviourEventAction.DeployIntent;
    event.medium = BehaviourEventMedium.Button;
    event.space = MetricsEventSpace.Workspace;
    event.screen_name = MetricsEventScreenName.Dashboard;
    return event;
  }

  public githubIntent(
    commonFields: CommonFields,
    commonUserFields: CommonUserFields,
    action: BehaviourEventAction,
    githubFields?: GithubEventFields,
  ): BehaviourEvent {
    const event = this.getBaseMetricsEvent(
      "behavioral",
      BehaviourEventAction.DeployIntent,
      commonFields,
      commonUserFields,
    ) as BehaviourEvent;
    event.action = action;
    event.medium = BehaviourEventMedium.Button;
    event.space = MetricsEventSpace.Workspace;
    event.screen_name = MetricsEventScreenName.Project;
    Object.assign(event, githubFields);
    return event;
  }

  public addDataStepEvent(
    commonFields: CommonFields,
    commonUserFields: CommonUserFields,
    action: BehaviourEventAction,
    medium: BehaviourEventMedium,
    space: MetricsEventSpace,
    screen_name: MetricsEventScreenName,
    addDataFields: AddDataBehaviourEventFields,
  ) {
    const event = this.getBaseMetricsEvent(
      "behavioral",
      BehaviourEventAction.AddDataIntent,
      commonFields,
      commonUserFields,
    ) as BehaviourEvent;
    event.action = action;
    event.medium = medium;
    event.space = space;
    event.screen_name = screen_name;
    Object.assign(event, addDataFields);
    return event;
  }

  public canvasControlEvent(
    commonFields: CommonFields,
    commonUserFields: CommonUserFields,
    action: BehaviourEventAction,
    canvas_name: string,
    control_kind: string | undefined,
    control_level: string | undefined,
  ): BehaviourEvent {
    const event = this.getBaseMetricsEvent(
      "behavioral",
      action,
      commonFields,
      commonUserFields,
    ) as BehaviourEvent;
    event.action = action;
    event.screen_name = MetricsEventScreenName.Canvas;
    event.resource_type = "canvas";
    event.resource_name = canvas_name;
    event.control_kind = control_kind;
    event.control_level = control_level;
    return event;
  }
}
