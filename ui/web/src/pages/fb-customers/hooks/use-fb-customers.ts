import { useCallback } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useHttp } from "@/hooks/use-ws";
import { queryKeys } from "@/lib/query-keys";

export const FB_STATUSES = ["has_phone", "chasing", "waiting_staff", "stopped", "out_of_window"] as const;
export type FbStatus = (typeof FB_STATUSES)[number];

export const FB_GENDERS = ["nam", "nu", "unknown"] as const;

/** Who knows the customer: the page bot, the zProfile machine, or both. */
export const FB_ORIGINS = ["bot", "zprofile", "both"] as const;
/** What the admin group heard: the number, the customer without a number, nothing. */
export const FB_REPORT_STATES = ["phone", "link", "none"] as const;
export type FbGenderFilter = (typeof FB_GENDERS)[number];

export interface FbSalesPage {
  page_id: string;
  name: string;
}

/** One fan-page customer as GET /v1/fbsales/customers returns it. */
export interface FbCustomer {
  page_id: string;
  psid: string;
  name?: string;
  /** Name the bot calls the customer by ("Tuấn"). */
  given_name?: string;
  gender?: "nam" | "nữ" | "";
  /** How the gender was learnt: "tên" (from the name) or "khách tự xưng". */
  gender_source?: string;
  /** Form of address the bot uses: "anh Tuấn", "chị Lan", "anh/chị". */
  call_name: string;
  customer_msgs: number;
  bot_msgs: number;
  staff_msgs: number;
  /** bot_msgs + staff_msgs */
  page_msgs: number;
  source: "ad" | "comment" | "inbox" | string;
  ad_id?: string;
  /** The clicked ad by name, once Meta has told it. Two ads can share a name; the ad set tells them apart. */
  ad?: { name: string; ad_set?: string; campaign?: string; link?: string; video?: boolean };
  post_id?: string;
  comment_id?: string;
  private_reply_at?: string;
  first_customer_at?: string;
  last_customer_at?: string;
  last_human_at?: string;
  last_bot_at?: string;
  answer_at?: string;
  phone?: string;
  phone_at?: string;
  reported: boolean;
  stopped: boolean;
  chases: number;
  last_chase_at?: string;
  next_chase_at?: string;
  in_window: boolean;
  window_ends_at?: string;
  marketing_opt_in: boolean;
  status: FbStatus;
  persona: string;
  last_activity_at?: string;
  transcript_lines: number;
  /** The page's Business Suite inbox (search the customer by name there). */
  inbox_url?: string;
  /** The link staff pasted, and what was read from it. Meta's API only
   * gives the PSID, so the direct chat link exists only after that. */
  fb_link?: string;
  fb_user_id?: string;
  chat_url?: string;
  profile_url?: string;
  meta_link?: string;
  origin: (typeof FB_ORIGINS)[number];
  /** "khách để lại" or "zProfile tự lấy" when zProfile brought the number. */
  phone_source?: string;
  carrier?: string;
  report_state: (typeof FB_REPORT_STATES)[number];
  reported_at?: string;
  link_reported_at?: string;
  returned_at?: string;
  z_seen_at?: string;
  /** Detail endpoint only. */
  z_messages?: string[];
  z_page_last?: string;
  transcript?: string[];
  pending?: string;
}

export type FbCounts = Record<FbStatus | "all", number>;

interface ListResponse {
  page_id: string;
  customers: FbCustomer[];
  counts: FbCounts;
  partial?: boolean;
}

/** Facebook pages with the sales bot turned on. */
export function useFbSalesPages() {
  const http = useHttp();
  const { data, isLoading } = useQuery({
    queryKey: queryKeys.fbCustomers.pages,
    queryFn: async () => (await http.get<{ pages: FbSalesPage[] }>("/v1/fbsales/pages")).pages ?? [],
    staleTime: 5 * 60_000,
  });
  return { pages: data ?? [], loading: isLoading };
}

export function useFbCustomers(filters: {
  pageId?: string;
  status?: string;
  gender?: string;
  origin?: string;
  reported?: string;
  q?: string;
}) {
  const http = useHttp();
  const queryClient = useQueryClient();
  const { pageId, status, gender, origin, reported, q } = filters;

  const { data, isLoading, isFetching, error } = useQuery({
    queryKey: queryKeys.fbCustomers.list({ pageId, status, gender, origin, reported, q }),
    queryFn: async () => {
      const params: Record<string, string> = { page_id: pageId! };
      if (status) params.status = status;
      if (gender) params.gender = gender;
      if (origin) params.origin = origin;
      if (reported) params.reported = reported;
      if (q) params.q = q;
      return http.get<ListResponse>("/v1/fbsales/customers", params);
    },
    enabled: !!pageId,
    placeholderData: (prev) => prev,
    staleTime: 30_000,
    refetchInterval: 60_000,
  });

  const refresh = useCallback(
    () => queryClient.invalidateQueries({ queryKey: queryKeys.fbCustomers.all }),
    [queryClient],
  );

  return {
    customers: data?.customers ?? [],
    counts: data?.counts,
    partial: data?.partial ?? false,
    loading: isLoading,
    fetching: isFetching,
    error,
    refresh,
  };
}

export function useFbCustomer(pageId: string | undefined, psid: string | undefined) {
  const http = useHttp();
  const { data, isLoading, error } = useQuery({
    queryKey: queryKeys.fbCustomers.detail(pageId ?? "", psid ?? ""),
    queryFn: () =>
      http.get<FbCustomer>(`/v1/fbsales/customers/${encodeURIComponent(psid!)}`, { page_id: pageId! }),
    enabled: !!pageId && !!psid,
    staleTime: 15_000,
  });
  return { customer: data, loading: isLoading, error };
}

/** Saves (or, with an empty link, clears) the Facebook link of a customer. */
export function useSetFbLink(pageId: string | undefined, psid: string | undefined) {
  const http = useHttp();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (link: string) =>
      http.put<FbCustomer>(`/v1/fbsales/customers/${encodeURIComponent(psid!)}/fb-link`, {
        page_id: pageId,
        link,
      }),
    onSuccess: (customer) => {
      queryClient.setQueryData(queryKeys.fbCustomers.detail(pageId ?? "", psid ?? ""), customer);
      void queryClient.invalidateQueries({ queryKey: queryKeys.fbCustomers.all });
    },
  });
}
