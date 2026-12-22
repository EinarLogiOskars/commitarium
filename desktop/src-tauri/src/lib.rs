#[cfg(target_os = "android")]
mod app_bar_android;
#[cfg(target_os = "ios")]
mod app_bar_ios;
#[cfg(target_os = "ios")]
mod app_layer_ios;
mod app_pages;
mod apps;
mod bootstrap;
mod call_window;
mod cli_updates;
mod coordinator_build;
mod desktop_services;
#[cfg(target_os = "android")]
mod device_key_android;
mod docker;
mod git_providers;
mod handoff;
mod host;
mod import;
#[cfg(target_os = "ios")]
mod keyboard_ios;
mod outputs;
mod preview;
mod preview_check;
mod process;
mod profiles;
mod push;
#[cfg(target_os = "android")]
mod push_android;
#[cfg(target_os = "ios")]
mod push_ios;
mod remote;
mod snapshot;
mod store;
mod updater;
mod voice;
#[cfg(target_os = "ios")]
mod voice_ios;

use tauri::Manager;

#[cfg(desktop)]
const QUIT_MENU_ITEM: &str = "quit";

/// The default menu, with a Quit of our own: the macOS one ends the app without
/// an exit request, which would skip the stop-services confirmation.
#[cfg(target_os = "macos")]
fn app_menu(app: &tauri::AppHandle) -> tauri::Result<tauri::menu::Menu<tauri::Wry>> {
    use tauri::menu::{Menu, MenuItem, MenuItemKind};

    let menu = Menu::default(app)?;
    if let Some(MenuItemKind::Submenu(app_submenu)) = menu.items()?.into_iter().next() {
        app_submenu.remove_at(app_submenu.items()?.len() - 1)?;
        app_submenu.append(&MenuItem::with_id(
            app,
            QUIT_MENU_ITEM,
            format!("Quit {}", app.package_info().name),
            true,
            Some("CmdOrCtrl+Q"),
        )?)?;
    }
    Ok(menu)
}

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    let builder = tauri::Builder::default();
    // Desktop updates come from GitHub releases; a phone updates from its store.
    #[cfg(desktop)]
    let builder = builder.plugin(tauri_plugin_updater::Builder::new().build());
    // A phone pairs from the commitarium:// line, scanned with its camera.
    #[cfg(mobile)]
    let builder = builder.plugin(tauri_plugin_deep_link::init());
    // Android keeps the device key with its Keystore (M7).
    #[cfg(target_os = "android")]
    let builder = builder.plugin(device_key_android::init());
    // And lays its bar over an app's own page.
    #[cfg(target_os = "android")]
    let builder = builder.plugin(app_bar_android::init());
    // And hears Firebase for push notifications (PUSH_PLAN.md, P4).
    #[cfg(target_os = "android")]
    let builder = builder.plugin(push_android::init());
    let app = builder
        .manage(desktop_services::ExitCoordinator::default())
        .manage(desktop_services::NotificationCoordinator::default())
        .manage(desktop_services::BackupCoordinator::default())
        .manage(updater::UpdateCoordinator::default())
        .manage(coordinator_build::CoordinatorBuild::default())
        .manage(host::Host::default())
        .plugin(tauri_plugin_opener::init())
        // HTTP client for the frontend to reach the local coordinator. The
        // capability scope (see capabilities/default.json) restricts it to the
        // coordinator's loopback origin — the network trust seam.
        .plugin(tauri_plugin_http::init())
        // Native folder picker for project import.
        .plugin(tauri_plugin_dialog::init())
        // Helpers' outputs exported as PDF render here, never in the main
        // window (outputs.rs).
        .manage(outputs::PrintPages::default())
        .register_uri_scheme_protocol(outputs::PRINT_SCHEME, |context, request| {
            outputs::serve_print_page(context.app_handle(), request.uri().path())
        })
        .plugin(tauri_plugin_notification::init())
        // A phone's main window shows other pages too (apps, Forgejo); those
        // get a way back (apps.rs).
        .on_page_load(|webview, payload| {
            #[cfg(mobile)]
            apps::page_loaded(webview, payload.url());
            #[cfg(desktop)]
            let _ = (webview, payload);
        })
        .setup(|app| {
            #[cfg(target_os = "ios")]
            keyboard_ios::hide_form_bar();
            #[cfg(target_os = "ios")]
            push_ios::install();
            #[cfg(desktop)]
            app.on_menu_event(|app, event| {
                if event.id() == QUIT_MENU_ITEM {
                    app.exit(0);
                }
            });
            #[cfg(target_os = "macos")]
            app.set_menu(app_menu(app.handle())?)?;
            // A phone has no Docker or host of its own (MOBILE_APP_PLAN.md).
            #[cfg(desktop)]
            docker::prepare_runtime(app.handle()).map_err(std::io::Error::other)?;
            // After the runtime, because the host inherits its environment.
            host::launch(app.handle());
            host::relay_events(app.handle().clone());
            // App windows' pages, served same-site with the apps (ADR-029).
            app_pages::start(app.handle());
            #[cfg(mobile)]
            app.manage(apps::BackFromApp::default());
            app.manage(apps::HeldTheme::default());
            Ok(())
        })
        // The renderer can invoke ONLY the commands listed here. This explicit
        // set is the trust boundary: no arbitrary shell, Docker, or filesystem
        // access reaches the untrusted UI.
        .invoke_handler(tauri::generate_handler![
            push::push_register,
            push::push_unregister,
            push::push_registered,
            push::push_take_tap,
            push::push_peek_tap,
            push::push_on_screen,
            voice::voice_available,
            voice::voice_start,
            voice::voice_stop,
            voice::voice_speak,
            voice::voice_play,
            voice::voice_hush,
            voice::voice_audio,
            voice::voice_read,
            voice::voice_read_stop,
            call_window::call_window_open,
            call_window::call_window_close,
            apps::open_app_window,
            apps::leave_app_page,
            apps::app_chat_shown,
            apps::app_chat_hidden,
            apps::open_in_app,
            apps::real_app,
            apps::open_real_app_in_browser,
            apps::real_app_status,
            apps::start_real_app,
            outputs::print_output,
            outputs::save_output,
            outputs::open_output,
            snapshot::webview_snapshot,
            snapshot::webview_snapshot_supported,
            cli_updates::agent_cli_status,
            coordinator_build::coordinator_freshness,
            coordinator_build::rebuild_coordinator,
            docker::launch_docker_desktop,
            docker::stack_start,
            docker::stack_up,
            docker::stack_down,
            docker::stack_update,
            host::host_connection,
            host::forgejo_address,
            bootstrap::get_forgejo_viewer_status,
            bootstrap::configure_forgejo_viewer,
            desktop_services::load_desktop_settings,
            desktop_services::save_desktop_settings,
            desktop_services::confirm_exit,
            desktop_services::cancel_exit,
            desktop_services::exit_prompt_shown,
            desktop_services::notify_attention,
            desktop_services::create_backup,
            desktop_services::inspect_backup,
            desktop_services::restore_backup,
            updater::check_desktop_update,
            updater::install_desktop_update,
            updater::restart_app,
            store::load_ui_state,
            store::save_ui_state,
            import::inspect_folder,
            import::import_project,
            import::get_project_source,
            import::delete_project,
            git_providers::probe_git_providers,
            git_providers::create_project_remote,
            handoff::synchronize_feature_locally,
            handoff::plain_folder::synchronize_feature_to_folder,
            handoff::project::get_project_sync_state,
            handoff::project::get_git_identity,
            handoff::project::initialize_project_local_repository,
            handoff::project::synchronize_project_locally,
            handoff::project::prepare_local_changes,
            handoff::project::record_local_changes_brought_in,
            handoff::project::preview_project_upstream_branch,
            handoff::project::publish_project_upstream_branch,
            handoff::upstream::preview_upstream_branch,
            handoff::upstream::publish_upstream_branch,
            host::coordinator_connection,
            remote::connection_mode,
            remote::use_this_computer,
            remote::connect_to_server,
            remote::use_server,
            remote::places,
            remote::rename_server,
            remote::sync_server_name,
            remote::forget_server,
            remote::move_server,
            preview::start_preview,
            preview::stop_preview,
            preview::reset_preview_data,
            preview::get_preview_status,
            preview::get_preview_logs,
            preview_check::run_preview_check,
            profiles::list_profiles,
            profiles::begin_login,
            profiles::submit_login_code,
            profiles::submit_api_key,
            profiles::cancel_login,
            profiles::verify_profile,
            profiles::disconnect_profile,
        ])
        .build(tauri::generate_context!())
        .expect("error while building tauri application");
    // Before the loop starts: a tap that opens the app is told early.
    #[cfg(target_os = "ios")]
    push_ios::stand_ready(app.handle());
    app.run(move |app, event| match event {
        // The red button closes the main window, and quits the app. Ask
        // before the window goes, since the quit question shows in it.
        tauri::RunEvent::WindowEvent {
            label,
            event: tauri::WindowEvent::CloseRequested { api, .. },
            ..
        } if label == "main" && !updater::is_restarting(app) => {
            let coordinator = app.state::<desktop_services::ExitCoordinator>();
            match desktop_services::begin_exit_stop(&coordinator) {
                desktop_services::ExitRequestAction::Prompt(request_id) => {
                    api.prevent_close();
                    desktop_services::decide_exit(app.clone(), request_id);
                }
                desktop_services::ExitRequestAction::Wait => api.prevent_close(),
                desktop_services::ExitRequestAction::Allow => {}
            }
        }
        tauri::RunEvent::ExitRequested { api, .. } if !updater::is_restarting(app) => {
            let coordinator = app.state::<desktop_services::ExitCoordinator>();
            match desktop_services::begin_exit_stop(&coordinator) {
                desktop_services::ExitRequestAction::Prompt(request_id) => {
                    api.prevent_exit();
                    desktop_services::decide_exit(app.clone(), request_id);
                }
                desktop_services::ExitRequestAction::Wait => api.prevent_exit(),
                desktop_services::ExitRequestAction::Allow => host::wind_down(app),
            }
        }
        tauri::RunEvent::Exit | tauri::RunEvent::ExitRequested { .. } => {
            host::wind_down(app);
        }
        // Back from the background: iOS may have taken the bridges'
        // listening sockets, so each listens again on its own port.
        // (RunEvent::Resumed is the event loop's, not the app's.) Under
        // the scene life cycle iOS 27 needs, tao sends no Resumed, only
        // Focused(true) as the scene becomes active; rearm leaves a port
        // that still answers alone, so running it on every focus is cheap.
        #[cfg(mobile)]
        tauri::RunEvent::WindowEvent {
            label,
            event: tauri::WindowEvent::Resumed | tauri::WindowEvent::Focused(true),
            ..
        } if label == "main" => {
            let pages = app.clone();
            tauri::async_runtime::spawn_blocking(move || app_pages::rearm(&pages));
            let bridges = host::open_bridges(app);
            tauri::async_runtime::spawn(async move {
                for bridge in bridges {
                    for port in bridge.rearm().await {
                        eprintln!("could not listen on port {port} again after resuming");
                    }
                }
            });
        }
        _ => {}
    });
}
