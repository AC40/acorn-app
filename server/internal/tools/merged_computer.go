package tools

func init() {
	mergedTools["computer_apps"] = merged{forms: []string{"computer_devices"}}
	mergedTools["computer_look"] = merged{forms: []string{"computer_screenshot", "computer_ui_tree", "computer_window_screenshot"}}
	mergedTools["computer_act"] = merged{forms: []string{"computer_ui_press", "computer_ui_set_value", "computer_type", "computer_key", "computer_open", "computer_click", "computer_scroll"}}
	mergedTools["computer_shell"] = merged{forms: []string{"computer_shell", "computer_applescript", "computer_read_file", "computer_write_file"}}
}
