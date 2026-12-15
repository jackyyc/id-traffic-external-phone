package com.id6x.lightbridge;

import android.content.Context;
import android.net.ConnectivityManager;
import android.net.LinkAddress;
import android.net.LinkProperties;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.net.RouteInfo;

import java.io.IOException;
import java.net.DatagramSocket;
import java.net.Inet4Address;
import java.net.InetAddress;
import java.net.InetSocketAddress;
import java.net.Socket;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;

/** 网络小工具：找车机热点网关、发一个 UDP 包。 */
final class Net {

    static final String VEHICLE_HOST = "10.173.189.1";
    private static final String VEHICLE_SUBNET = "10.173.189.";

    private Net() {
    }

    static boolean pair(Context context, String code) throws IOException {
        if (!code.matches("[1-9][0-9]{5}")) return false;
        Network network = vehicleWifi(context);
        if (network == null) throw new IOException("Vehicle hotspot unavailable");
        try (Socket socket = network.getSocketFactory().createSocket()) {
            socket.connect(new InetSocketAddress(VEHICLE_HOST, 47801), 3500);
            socket.setSoTimeout(5000);
            socket.getOutputStream().write(("PAIR " + code + "\n").getBytes(StandardCharsets.US_ASCII));
            InputStream input = socket.getInputStream();
            byte[] expected = "PAIR_SAVED\n".getBytes(StandardCharsets.US_ASCII);
            for (byte value : expected) if (input.read() != value) return false;
            return true;
        }
    }

    static boolean isVehicleHost(String host) {
        return host != null && host.startsWith(VEHICLE_SUBNET);
    }

    @SuppressWarnings("deprecation")
    static Network vehicleWifi(Context context) {
        ConnectivityManager cm = context.getSystemService(ConnectivityManager.class);
        if (cm == null) return null;
        for (Network candidate : cm.getAllNetworks()) {
            NetworkCapabilities caps = cm.getNetworkCapabilities(candidate);
            if (caps == null || !caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI)
                    || !caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_VPN)) continue;
            LinkProperties properties = cm.getLinkProperties(candidate);
            if (properties == null) continue;
            for (LinkAddress address : properties.getLinkAddresses()) {
                if (address.getAddress() instanceof Inet4Address
                        && isVehicleHost(address.getAddress().getHostAddress())) return candidate;
            }
        }
        return null;
    }

    private static Network displayNetwork(Context context, ConnectivityManager cm) {
        Network vehicle = vehicleWifi(context);
        return vehicle != null ? vehicle : cm.getActiveNetwork();
    }

    static String bridgeHost(Prefs prefs) {
        String configured = prefs.host();
        return configured == null || configured.isEmpty() || "auto".equals(configured)
                || "broadcast".equals(configured) ? VEHICLE_HOST : configured;
    }

    static boolean isUnicastVehicleHost(String host) {
        if (!isVehicleHost(host)) return false;
        String suffix = host.substring(VEHICLE_SUBNET.length());
        if (!suffix.matches("[1-9][0-9]{0,2}")) return false;
        return Integer.parseInt(suffix) <= 254;
    }

    static DatagramSocket openVehicleSocket(Context context, Network network) throws IOException {
        DatagramSocket socket = new DatagramSocket();
        try {
            network.bindSocket(socket);
            return socket;
        } catch (IOException | SecurityException e) {
            socket.close();
            ConnectivityManager cm = context.getSystemService(ConnectivityManager.class);
            if (cm != null && network.equals(cm.getActiveNetwork())) {
                return new DatagramSocket();
            }
            throw e;
        }
    }

    /** 当前 Wi-Fi 的默认网关，通常就是车机热点地址（10.173.189.1）。 */
    static String wifiGateway(Context context) {
        try {
            ConnectivityManager cm = (ConnectivityManager) context.getSystemService(Context.CONNECTIVITY_SERVICE);
            if (cm == null) {
                return null;
            }
            Network network = displayNetwork(context, cm);
            if (network == null) {
                return null;
            }
            NetworkCapabilities caps = cm.getNetworkCapabilities(network);
            if (caps == null || !caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI)) {
                return null;
            }
            LinkProperties lp = cm.getLinkProperties(network);
            if (lp == null) {
                return null;
            }
            for (RouteInfo route : lp.getRoutes()) {
                if (route.isDefaultRoute() && route.getGateway() instanceof Inet4Address) {
                    return route.getGateway().getHostAddress();
                }
            }
        } catch (Exception ignored) {
        }
        return null;
    }

    static String localIpv4(Context context) {
        try {
            ConnectivityManager cm = (ConnectivityManager) context.getSystemService(Context.CONNECTIVITY_SERVICE);
            if (cm == null) {
                return "";
            }
            Network network = displayNetwork(context, cm);
            if (network == null) {
                return "";
            }
            LinkProperties lp = cm.getLinkProperties(network);
            if (lp == null) {
                return "";
            }
            for (LinkAddress address : lp.getLinkAddresses()) {
                if (address.getAddress() instanceof Inet4Address) {
                    return address.getAddress().getHostAddress();
                }
            }
        } catch (Exception ignored) {
        }
        return "";
    }

}
