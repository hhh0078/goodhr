/** 本文件将全局新手流程控制器接入遮罩界面，保持跨后台页面的同一份教程状态。 */
"use client";
import OnboardingExperience from "./OnboardingExperience";
import { useInteractiveOnboarding, type InteractiveOnboardingOptions } from "./useInteractiveOnboarding";

/** InteractiveOnboarding 展示当前账号的邀请、操作引导和真实完成反馈。 */
export default function InteractiveOnboarding({ installerActive, ...options }: InteractiveOnboardingOptions & { installerActive: boolean }) {
  const view = useInteractiveOnboarding({ ...options, blocked: options.blocked || installerActive });
  // 保持状态轮询，安装窗口关闭后回到原步骤。短暂断连时也不能用连接引导盖住错误。
  if (installerActive || (view.phase === "active" && view.step === "runtime-install")) return null;
  return <OnboardingExperience key={options.identity} {...view} />;
}
