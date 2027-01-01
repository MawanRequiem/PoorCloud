package main

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
	"github.com/godbus/dbus/v5/prop"
)

const trayItemPath = dbus.ObjectPath("/StatusNotifierItem")
const trayMenuPath = dbus.ObjectPath("/MenuBar")
const trayItemInterface = "org.kde.StatusNotifierItem"
const trayMenuInterface = "com.canonical.dbusmenu"
const trayWatcher = "org.kde.StatusNotifierWatcher"

type linuxTrayItem struct{ action func(int) }

func (t linuxTrayItem) Activate(x, y int32) *dbus.Error          { go t.action(trayOpen); return nil }
func (t linuxTrayItem) SecondaryActivate(x, y int32) *dbus.Error { go t.action(trayOpen); return nil }
func (t linuxTrayItem) ContextMenu(x, y int32) *dbus.Error       { return nil }

type trayMenuLayout struct {
	ID         int32
	Properties map[string]dbus.Variant
	Children   []dbus.Variant
}
type trayMenuProperties struct {
	ID         int32
	Properties map[string]dbus.Variant
}
type trayMenuEvent struct {
	ID        int32
	Event     string
	Data      dbus.Variant
	Timestamp uint32
}
type linuxTrayMenu struct {
	action   func(int)
	summary  func() string
	revision *atomic.Uint32
}

func (m linuxTrayMenu) properties(id int32) map[string]dbus.Variant {
	if id == 0 {
		return map[string]dbus.Variant{"children-display": dbus.MakeVariant("submenu")}
	}
	if id == 6 {
		return map[string]dbus.Variant{"label": dbus.MakeVariant(m.summary()), "enabled": dbus.MakeVariant(false)}
	}
	if id > 0 && id <= int32(len(trayActions)) {
		return map[string]dbus.Variant{"label": dbus.MakeVariant(trayActions[id-1]), "enabled": dbus.MakeVariant(true)}
	}
	return nil
}
func (m linuxTrayMenu) GetLayout(id, depth int32, names []string) (uint32, trayMenuLayout, *dbus.Error) {
	layout := trayMenuLayout{ID: id, Properties: m.properties(id), Children: []dbus.Variant{}}
	if id == 0 && depth != 0 {
		for _, child := range []int32{6, 1, 2, 3, 4, 5} {
			layout.Children = append(layout.Children, dbus.MakeVariant(trayMenuLayout{ID: child, Properties: m.properties(child), Children: []dbus.Variant{}}))
		}
	}
	return m.revision.Load(), layout, nil
}
func (m linuxTrayMenu) GetGroupProperties(ids []int32, names []string) ([]trayMenuProperties, *dbus.Error) {
	result := make([]trayMenuProperties, 0, len(ids))
	for _, id := range ids {
		result = append(result, trayMenuProperties{id, m.properties(id)})
	}
	return result, nil
}
func (m linuxTrayMenu) GetProperty(id int32, name string) (dbus.Variant, *dbus.Error) {
	if v, ok := m.properties(id)[name]; ok {
		return v, nil
	}
	return dbus.MakeVariant(""), dbus.NewError("com.canonical.dbusmenu.Error", []interface{}{"unknown property"})
}
func (m linuxTrayMenu) Event(id int32, event string, data dbus.Variant, timestamp uint32) *dbus.Error {
	if event == "clicked" && id > 0 && id <= int32(len(trayActions)) {
		go m.action(int(id))
	}
	return nil
}
func (m linuxTrayMenu) EventGroup(events []trayMenuEvent) ([]int32, *dbus.Error) {
	for _, e := range events {
		m.Event(e.ID, e.Event, e.Data, e.Timestamp)
	}
	return []int32{}, nil
}
func (m linuxTrayMenu) AboutToShow(id int32) (bool, *dbus.Error) { return true, nil }
func (m linuxTrayMenu) AboutToShowGroup(ids []int32) ([]int32, []int32, *dbus.Error) {
	return ids, []int32{}, nil
}

func runNativeTray(ctx context.Context, available func(bool), action func(int), summary func() string) {
	defer available(false)
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return
	}
	defer conn.Close()
	if err := conn.Export(linuxTrayItem{action}, trayItemPath, trayItemInterface); err != nil {
		return
	}
	var revision atomic.Uint32
	revision.Store(1)
	menu := linuxTrayMenu{action, summary, &revision}
	if err := conn.Export(menu, trayMenuPath, trayMenuInterface); err != nil {
		return
	}
	menuProps, err := prop.Export(conn, trayMenuPath, prop.Map{trayMenuInterface: {"Version": {Value: uint32(3)}, "TextDirection": {Value: "ltr"}, "Status": {Value: "normal"}, "IconThemePath": {Value: []string{}}}})
	if err != nil {
		return
	}
	itemProps, err := prop.Export(conn, trayItemPath, prop.Map{trayItemInterface: {
		"Category": {Value: "ApplicationStatus"}, "Id": {Value: "poorcloud"}, "Title": {Value: "PoorCloud"}, "Status": {Value: "Active"}, "WindowId": {Value: uint32(0)}, "IconName": {Value: "network-server"}, "IconPixmap": {Value: []struct {
			Width, Height int32
			Bytes         []byte
		}{}}, "ItemIsMenu": {Value: false}, "Menu": {Value: trayMenuPath},
	}})
	if err != nil {
		return
	}
	for _, entry := range []struct {
		path   dbus.ObjectPath
		iface  string
		object interface{}
		props  *prop.Properties
	}{
		{trayItemPath, trayItemInterface, linuxTrayItem{action}, itemProps},
		{trayMenuPath, trayMenuInterface, menu, menuProps},
	} {
		node := &introspect.Node{Name: string(entry.path), Interfaces: []introspect.Interface{
			{Name: entry.iface, Methods: introspect.Methods(entry.object), Properties: entry.props.Introspection(entry.iface)},
			prop.IntrospectData,
		}}
		if entry.iface == trayMenuInterface {
			node.Interfaces[0].Signals = []introspect.Signal{{Name: "LayoutUpdated", Args: []introspect.Arg{{Type: "u"}, {Type: "i"}}}}
		}
		if err := conn.Export(introspect.NewIntrospectable(node), entry.path, "org.freedesktop.DBus.Introspectable"); err != nil {
			return
		}
	}
	watcher := conn.Object(trayWatcher, "/StatusNotifierWatcher")
	var previousOwner string
	var previousSummary string
	check := func() {
		ctx, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		var owner string
		if err := conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.GetNameOwner", 0, trayWatcher).Store(&owner); err != nil {
			previousOwner = ""
			available(false)
			return
		}
		var host bool
		if err := watcher.CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, trayWatcher, "IsStatusNotifierHostRegistered").Store(&host); err != nil || !host {
			previousOwner = ""
			available(false)
			return
		}
		if owner != previousOwner {
			available(false)
			if err := watcher.CallWithContext(ctx, trayWatcher+".RegisterStatusNotifierItem", 0, string(trayItemPath)).Err; err != nil {
				return
			}
			previousOwner = owner
		}
		var items []string
		if err := watcher.CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, trayWatcher, "RegisteredStatusNotifierItems").Store(&items); err != nil {
			previousOwner = ""
			available(false)
			return
		}
		for _, item := range items {
			if item == conn.Names()[0]+string(trayItemPath) || item == conn.Names()[0] {
				available(true)
				if text := summary(); text != previousSummary {
					previousSummary = text
					_ = conn.Emit(trayMenuPath, trayMenuInterface+".LayoutUpdated", revision.Add(1), int32(0))
				}
				return
			}
		}
		previousOwner = ""
		available(false)
	}
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	check()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			check()
		}
	}
}
