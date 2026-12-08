import type {
  AddDataBehaviourEventFields,
  BehaviourEventAction,
  BehaviourEventMedium,
} from "@rilldata/web-common/metrics/service/BehaviourEventTypes";
import type { GithubEventFields } from "@rilldata/web-common/metrics/service/GithubEventTypes";
import type { MetricsService } from "@rilldata/web-common/metrics/service/MetricsService";
import type {
  CommonUserFields,
  MetricsEventScreenName,
  MetricsEventSpace,
} from "@rilldata/web-common/metrics/service/MetricsTypes";
import MD5 from "crypto-js/md5";
import type {
  SourceConnectionType,
  SourceFileType,
} from "./service/SourceEventTypes";

// TODO: simplify telemetry code to fewer classes and layers
export class BehaviourEventHandler {
  public constructor(
    private readonly metricsService: MetricsService,
    private readonly commonUserMetrics: CommonUserFields,
  ) {
    this.commonUserMetrics = commonUserMetrics;
  }

  public firePageViewEvent(
    screen_name: MetricsEventScreenName,
    resource_type: string,
    resource_name: string,
  ) {
    return this.metricsService.dispatch("pageViewEvent", [
      this.commonUserMetrics,
      screen_name,
      resource_type,
      resource_name,
    ]);
  }

  public fireNavigationEvent(
    entity_name: string,
    medium: BehaviourEventMedium,
    space: MetricsEventSpace,
    source_screen: MetricsEventScreenName,
    screen_name: MetricsEventScreenName,
  ) {
    const hashedName = MD5(entity_name).toString();
    return this.metricsService.dispatch("navigationEvent", [
      this.commonUserMetrics,
      hashedName,
      medium,
      space,
      source_screen,
      screen_name,
    ]);
  }

  public fireSplashEvent(
    action: BehaviourEventAction,
    medium: BehaviourEventMedium,
    space: MetricsEventSpace,
    project_id = "",
  ) {
    return this.metricsService.dispatch("splashEvent", [
      this.commonUserMetrics,
      action,
      medium,
      space,
      project_id,
    ]);
  }

  public fireSourceSuccessEvent(
    medium: BehaviourEventMedium,
    screen_name: MetricsEventScreenName,
    space: MetricsEventSpace,
    connection_type: SourceConnectionType,
    file_type: SourceFileType,
    glob: boolean,
  ) {
    return this.metricsService.dispatch("sourceSuccess", [
      this.commonUserMetrics,
      medium,
      screen_name,
      space,
      connection_type,
      file_type,
      glob,
    ]);
  }

  public fireSourceTriggerEvent(
    action: BehaviourEventAction,
    medium: BehaviourEventMedium,
    screen_name: MetricsEventScreenName,
    space: MetricsEventSpace,
  ) {
    return this.metricsService.dispatch("sourceTrigger", [
      this.commonUserMetrics,
      action,
      medium,
      screen_name,
      space,
    ]);
  }

  public fireDeployEvent(action: BehaviourEventAction) {
    return this.metricsService.dispatch("deployEvent", [
      this.commonUserMetrics,
      action,
    ]);
  }

  public fireGithubIntentEvent(
    action: BehaviourEventAction,
    githubFields?: GithubEventFields,
  ) {
    return this.metricsService.dispatch("githubIntent", [
      this.commonUserMetrics,
      action,
      githubFields,
    ]);
  }

  public fireAddDataStepEvent(
    action: BehaviourEventAction,
    medium: BehaviourEventMedium,
    space: MetricsEventSpace,
    screen_name: MetricsEventScreenName,
    addDataFields: AddDataBehaviourEventFields,
  ) {
    return this.metricsService.dispatch("addDataStepEvent", [
      this.commonUserMetrics,
      action,
      medium,
      space,
      screen_name,
      addDataFields,
    ]);
  }

  /**
   * A viewer changed or reset viewer controls of a canvas, or an author added one.
   * The canvas name is sent unhashed, like the resource of a page view.
   */
  public fireCanvasControlEvent(
    action: BehaviourEventAction,
    canvas_name: string,
    control_kind?: string,
    control_level?: string,
  ) {
    return this.metricsService.dispatch("canvasControlEvent", [
      this.commonUserMetrics,
      action,
      canvas_name,
      control_kind,
      control_level,
    ]);
  }
}
