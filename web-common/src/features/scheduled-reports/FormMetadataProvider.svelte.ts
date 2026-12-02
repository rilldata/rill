import { page } from "$app/state";
import {
  createAdminServiceGetCurrentUser,
  createAdminServiceListProjectMemberUsers,
  type V1ProjectPermissions,
} from "@rilldata/web-admin/client";
import { RuntimeClient } from "@rilldata/web-common/runtime-client/v2";
import { EmbedStore } from "@rilldata/web-common/features/embeds/embed-store.ts";
import { getOrgAndProjectForEmbed } from "@rilldata/web-common/features/embeds/selectors.ts";
import { createRuntimeServiceListNotifierConnectors } from "@rilldata/web-common/runtime-client";

/**
 * Creates a mutation used by a form, i.e. the create/edit mutation or the delete mutation.
 * Admin mutations authenticate using cookies, embed mutations authenticate using the embed's admin token.
 */
export type MutationFactory<M> = {
  admin: () => M;
  embed: (adminToken: string) => M;
};

/**
 * Creates the admin or embed variant of a mutation, depending on whether the app is embedded.
 * It must be called during component initialization, since mutations read the query client from the component context.
 */
export function createMutationFromFactory<M>(factory: MutationFactory<M>): M {
  const embedInstance = EmbedStore.getInstance();
  return embedInstance
    ? factory.embed(embedInstance.adminToken)
    : factory.admin();
}

/**
 * Provides the metadata needed by alert and report forms,
 * abstracting away whether the form is rendered in Rill Cloud or in an embed.
 */
export interface FormMetadataProvider<M, D> {
  mutation: M;
  deleteMutation: D;

  organization: string;
  project: string;
  pageBasePath: string;

  userEmail: string;
  // True until the current user has loaded.
  isLoading: boolean;
  // The emails of the project's members, which the recipients of a report that runs as the recipient must be part of.
  // Undefined when the current user is not allowed to list the project's members, so the recipients cannot be checked,
  // or when the form doesn't check its recipients (see loadProjectMembers in createFormMetadataProvider).
  projectMembersSet: Set<string> | undefined;
  hasSlackNotifier: boolean;
  hasWebhookNotifier: boolean;

  cleanup(): void;
}

/**
 * Set loadProjectMembers for forms that check their recipients against the project's members (see projectMembersSet).
 * It's off by default, since listing the members of a large project is expensive.
 */
export function createFormMetadataProvider<M, D>(
  client: RuntimeClient,
  mutationFactory: MutationFactory<M>,
  deleteMutationFactory: MutationFactory<D>,
  { loadProjectMembers = false }: { loadProjectMembers?: boolean } = {},
): FormMetadataProvider<M, D> {
  const mutation = createMutationFromFactory(mutationFactory);
  const deleteMutation = createMutationFromFactory(deleteMutationFactory);
  return EmbedStore.isEmbedded()
    ? new EmbedFormMetadataProvider(client, mutation, deleteMutation)
    : new AdminFormMetadataProvider(
        client,
        mutation,
        deleteMutation,
        loadProjectMembers,
      );
}

class AdminFormMetadataProvider<M, D> implements FormMetadataProvider<M, D> {
  public mutation: M;
  public deleteMutation: D;

  public organization: string;
  public project: string;
  public pageBasePath: string;

  public userEmail = $state<string>("");
  public isLoading = $state(true);
  public projectMembersSet = $state<Set<string> | undefined>(new Set());
  public hasSlackNotifier = $state(false);
  public hasWebhookNotifier = $state(false);

  private readonly userUnsub: () => void;
  private readonly projectMembersUnsub: () => void;
  private readonly notifiersUnsub: () => void;

  public constructor(
    client: RuntimeClient,
    mutation: M,
    deleteMutation: D,
    loadProjectMembers: boolean,
  ) {
    this.mutation = mutation;
    this.deleteMutation = deleteMutation;

    this.organization = page.params.organization;
    this.project = page.params.project;
    this.pageBasePath = `/${this.organization}/${this.project}/-`;

    const user = createAdminServiceGetCurrentUser();
    this.userUnsub = user.subscribe((userResp) => {
      this.isLoading = userResp.isPending;
      if (!userResp.data?.user?.email) return;
      this.userEmail = userResp.data.user.email;
    });

    // Only users who can read the project's members can list them; the admin server rejects everyone else.
    // Viewers can create reports without that permission, so their recipients go unchecked.
    const projectPermissions = page.data.projectPermissions as
      | V1ProjectPermissions
      | undefined;
    if (loadProjectMembers && projectPermissions?.readProjectMembers) {
      const listProjectMemberUsersQuery =
        createAdminServiceListProjectMemberUsers(
          this.organization,
          this.project,
        );
      this.projectMembersUnsub = listProjectMemberUsersQuery.subscribe(
        (projectMembersResp) => {
          this.projectMembersSet = new Set(
            projectMembersResp.data?.members?.map((m) => m.userEmail!) ?? [],
          );
        },
      );
    } else {
      this.projectMembersSet = undefined;
      this.projectMembersUnsub = () => {};
    }

    const notifierConnectorsQuery = createRuntimeServiceListNotifierConnectors(
      client,
      {},
    );
    this.notifiersUnsub = notifierConnectorsQuery.subscribe(
      (notifierConnectorsResp) => {
        const connectors = notifierConnectorsResp?.data?.connectors;
        this.hasSlackNotifier = !!connectors?.some((c) => c.name === "slack");
        this.hasWebhookNotifier = !!connectors?.some(
          (c) => c.name === "webhook",
        );
      },
    );
  }

  public cleanup() {
    this.userUnsub();
    this.projectMembersUnsub();
    this.notifiersUnsub();
  }
}

class EmbedFormMetadataProvider<M, D> implements FormMetadataProvider<M, D> {
  public mutation: M;
  public deleteMutation: D;

  public organization = $state("");
  public project = $state("");
  public pageBasePath = "/-/embed";
  public userEmail = "";
  public isLoading = false;
  public projectMembersSet = new Set<string>();
  public hasSlackNotifier = false; // not support in embed
  public hasWebhookNotifier = false; // not support in embed

  private readonly orgAndProjectUnsub: () => void;

  public constructor(client: RuntimeClient, mutation: M, deleteMutation: D) {
    const embedInstance = EmbedStore.getInstance();
    if (!embedInstance) {
      throw new Error("missing embed instance");
    }
    this.userEmail = embedInstance.userEmail;
    this.projectMembersSet = new Set([this.userEmail]);

    this.mutation = mutation;
    this.deleteMutation = deleteMutation;

    this.orgAndProjectUnsub = getOrgAndProjectForEmbed(client).subscribe(
      ({ organization, project }) => {
        this.organization = organization;
        this.project = project;
      },
    );
  }

  public cleanup() {
    this.orgAndProjectUnsub();
  }
}
