import UGOSCore from "@ugreen-nas/core";
import cloudWindow from "@ugreen-nas/core/cloudWindow";

const ready = UGOSCore.init();

// Refresh via the host for every request. Tokens stay out of URLs and web storage.
export async function gatewayHeaders() {
  await ready;
  const info = await cloudWindow.useCapacity("getThirdToken", undefined, 6000);
  if (typeof info?.third_token !== "string" || !info.third_token.trim())
    throw Error("绿联登录已失效");
  return {
    "Ugreen-Ttk": info.third_token as string,
    "X-Databass-Request": "1",
  };
}
