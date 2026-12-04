// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { Component, type ErrorInfo, type ReactNode } from "react";
import { useTranslation } from "react-i18next";

export function Crashed() {
  const { t } = useTranslation();
  return (
    <div role="alert">
      <p>{t("common.crashed")}</p>
      <p>
        <a href="/">{t("common.crashed_back")}</a>
      </p>
    </div>
  );
}

// ErrorBoundary keeps a render error from blanking the whole interface: a plain sentence and a
// way back, in the user's language. A new resetKey (a navigation, even to the same address) tries
// the screen again.
export class ErrorBoundary extends Component<{ children: ReactNode; resetKey?: string }, { failed: boolean }> {
  state = { failed: false };

  static getDerivedStateFromError() {
    return { failed: true };
  }

  componentDidUpdate(prev: { resetKey?: string }) {
    if (this.state.failed && prev.resetKey !== this.props.resetKey) this.setState({ failed: false });
  }

  componentDidCatch(error: Error, info: ErrorInfo) {
    console.error(error, info.componentStack);
  }

  render() {
    return this.state.failed ? <Crashed /> : this.props.children;
  }
}
