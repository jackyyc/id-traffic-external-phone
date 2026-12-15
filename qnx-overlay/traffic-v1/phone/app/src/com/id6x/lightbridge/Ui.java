package com.id6x.lightbridge;

import android.content.Context;
import android.graphics.Color;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
import android.text.InputType;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.TextView;

/** 纯代码搭界面所需的小工具，避免引入 AppCompat 与 XML 资源。 */
final class Ui {

    static final int BG = 0xFF0E1013;
    static final int CARD = 0xFF171A1F;
    static final int CARD_2 = 0xFF1D2128;
    static final int TEXT = 0xFFE8EAED;
    static final int DIM = 0xFF9AA0A6;
    static final int FAINT = 0xFF6B7076;
    static final int ACCENT = 0xFF3B82F6;
    static final int GOOD = 0xFF32D74B;
    static final int WARN = 0xFFFF9F0A;
    static final int BAD = 0xFFFF453A;

    private Ui() {
    }

    static int dp(Context context, float value) {
        return Math.round(value * context.getResources().getDisplayMetrics().density);
    }

    static GradientDrawable rounded(Context context, int color, float radiusDp) {
        GradientDrawable drawable = new GradientDrawable();
        drawable.setColor(color);
        drawable.setCornerRadius(dp(context, radiusDp));
        return drawable;
    }

    static GradientDrawable roundedStroke(Context context, int color, float radiusDp, int strokeColor, float strokeDp) {
        GradientDrawable drawable = rounded(context, color, radiusDp);
        drawable.setStroke(dp(context, strokeDp), strokeColor);
        return drawable;
    }

    static LinearLayout column(Context context) {
        LinearLayout layout = new LinearLayout(context);
        layout.setOrientation(LinearLayout.VERTICAL);
        return layout;
    }

    static LinearLayout row(Context context) {
        LinearLayout layout = new LinearLayout(context);
        layout.setOrientation(LinearLayout.HORIZONTAL);
        layout.setGravity(Gravity.CENTER_VERTICAL);
        return layout;
    }

    static TextView text(Context context, String value, float sp, int color, boolean bold) {
        TextView view = new TextView(context);
        view.setText(value);
        view.setTextSize(sp);
        view.setTextColor(color);
        if (bold) {
            view.setTypeface(Typeface.DEFAULT_BOLD);
        }
        return view;
    }

    static TextView mono(Context context, String value, float sp, int color) {
        TextView view = text(context, value, sp, color, false);
        view.setTypeface(Typeface.MONOSPACE);
        return view;
    }

    static TextView label(Context context, String value) {
        TextView view = text(context, value, 11.5f, DIM, true);
        view.setLetterSpacing(0.08f);
        return view;
    }

    static LinearLayout card(Context context) {
        LinearLayout layout = column(context);
        layout.setBackground(roundedStroke(context, CARD, 18, 0x14FFFFFF, 1));
        int pad = dp(context, 16);
        layout.setPadding(pad, pad, pad, pad);
        return layout;
    }

    static Button button(Context context, String value, boolean primary) {
        Button button = new Button(context);
        button.setText(value);
        button.setTextSize(15);
        button.setAllCaps(false);
        button.setTextColor(primary ? Color.WHITE : TEXT);
        button.setTypeface(Typeface.DEFAULT_BOLD);
        button.setGravity(Gravity.CENTER);
        button.setPadding(dp(context, 16), dp(context, 12), dp(context, 16), dp(context, 12));
        button.setMinHeight(0);
        button.setMinWidth(0);
        button.setBackground(rounded(context, primary ? ACCENT : CARD_2, 13));
        button.setStateListAnimator(null);
        return button;
    }

    static EditText edit(Context context, String hint, int inputType) {
        EditText edit = new EditText(context);
        edit.setHint(hint);
        edit.setHintTextColor(FAINT);
        edit.setTextColor(TEXT);
        edit.setTextSize(15);
        edit.setInputType(inputType);
        edit.setSingleLine(true);
        edit.setBackground(roundedStroke(context, CARD_2, 12, 0x14FFFFFF, 1));
        int pad = dp(context, 12);
        edit.setPadding(pad, dp(context, 9), pad, dp(context, 9));
        return edit;
    }

    static View spacer(Context context, int heightDp) {
        View view = new View(context);
        view.setLayoutParams(new LinearLayout.LayoutParams(1, dp(context, heightDp)));
        return view;
    }

    static View divider(Context context) {
        View view = new View(context);
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, Math.max(1, dp(context, 0.7f)));
        lp.topMargin = dp(context, 10);
        lp.bottomMargin = dp(context, 10);
        view.setLayoutParams(lp);
        view.setBackgroundColor(0x14FFFFFF);
        return view;
    }

    static void margins(View view, int leftDp, int topDp, int rightDp, int bottomDp) {
        ViewGroup.LayoutParams raw = view.getLayoutParams();
        if (!(raw instanceof ViewGroup.MarginLayoutParams)) {
            return;
        }
        ViewGroup.MarginLayoutParams lp = (ViewGroup.MarginLayoutParams) raw;
        Context context = view.getContext();
        lp.setMargins(dp(context, leftDp), dp(context, topDp), dp(context, rightDp), dp(context, bottomDp));
        view.setLayoutParams(lp);
    }

    static LinearLayout.LayoutParams weight(float weight) {
        return new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, weight);
    }

    static LinearLayout.LayoutParams wrap() {
        return new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
    }

    static LinearLayout.LayoutParams full() {
        return new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
    }

    static LinearLayout.LayoutParams fixed(Context context, int widthDp, int heightDp) {
        return new LinearLayout.LayoutParams(dp(context, widthDp), dp(context, heightDp));
    }
}
