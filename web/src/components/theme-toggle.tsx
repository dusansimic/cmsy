import { Monitor, Moon, Sun } from "lucide-react";
import { useTranslation } from "react-i18next";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { useThemeStore } from "@/stores/theme";

const options = [
  { theme: "system", icon: Monitor, label: "theme.system" },
  { theme: "light", icon: Sun, label: "theme.light" },
  { theme: "dark", icon: Moon, label: "theme.dark" },
] as const;

export function ThemeToggle() {
  const { t } = useTranslation();
  const theme = useThemeStore((state) => state.theme);
  const setTheme = useThemeStore((state) => state.setTheme);

  return (
    <ToggleGroup
      aria-label={t("theme.label")}
      variant="outline"
      spacing={1}
      value={[theme]}
      // A press on the selected item gives an empty list. Keep the selection then.
      onValueChange={([next]) => {
        const option = options.find(({ theme: value }) => value === next);
        if (option) {
          setTheme(option.theme);
        }
      }}
    >
      {options.map(({ theme: value, icon: Icon, label }) => (
        <ToggleGroupItem
          key={value}
          value={value}
          aria-label={t(label)}
          title={t(label)}
          // The default pressed color has too little contrast.
          className="aria-pressed:bg-primary aria-pressed:text-primary-foreground aria-pressed:hover:bg-primary aria-pressed:hover:text-primary-foreground"
        >
          <Icon aria-hidden="true" />
        </ToggleGroupItem>
      ))}
    </ToggleGroup>
  );
}
